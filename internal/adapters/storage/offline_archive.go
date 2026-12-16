package storage

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"warigari/internal/adapters/gitclient"
	"warigari/internal/domain"
)

func (s *Store) decodeOffline(docs map[string][]byte) (OfflinePackage, error) {
	var p OfflinePackage
	for name, dst := range map[string]any{"manifest.json": &p.OfflineManifest, "profiles.json": &p.Profiles, "environments.json": &p.Environments} {
		raw := docs[name]
		if _, err := domain.Parse(raw); err != nil {
			return p, err
		}
		d := json.NewDecoder(bytes.NewReader(raw))
		d.DisallowUnknownFields()
		if err := d.Decode(dst); err != nil {
			return p, offlineInvalid()
		}
	}
	w, err := domain.DecodeWorkspaceTransfer(docs["workspace.json"], s.Validator)
	if err != nil {
		return p, err
	}
	p.workspace = w
	p.WorkspaceID = w.ID
	if p.Format != "warigari.offline" || p.Version != 1 || len(w.Repositories) == 0 || len(p.Pins.Entries) != len(w.Repositories) || len(p.Environments) != len(w.Repositories) {
		return p, offlineInvalid()
	}
	if err = s.Validator.CheckTyped("restore-manifest", p.Pins, nil); err != nil {
		return p, err
	}
	paths := domain.WorkspacePaths(w)
	repos := map[string]domain.Repository{}
	for _, r := range w.Repositories {
		repos[r.ID] = r
	}
	required := map[string]bool{}
	for _, pin := range p.Pins.Entries {
		id := pinID(pin)
		r, ok := repos[id]
		_, env := p.Environments[id]
		if !ok || !env || paths[id] != pin.Path || !pin.matchesPlacement(r) || offlineRemote(r) != pin.Remote || !restoreCommit.MatchString(pin.Revision) {
			return p, offlineInvalid()
		}
		delete(repos, id)
		required[pin.Remote+"@"+pin.Revision] = true
	}
	for _, o := range p.Objects {
		if !required[o.key()] || o.Parent != "" && !restoreCommit.MatchString(o.Parent) {
			return p, offlineInvalid()
		}
		delete(required, o.key())
	}
	if len(required) != 0 {
		return p, offlineInvalid()
	}
	return p, nil
}

type offlineReader struct {
	ctx context.Context
	r   io.Reader
}

func (r offlineReader) Read(b []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.r.Read(b)
}
func offlineCopy(ctx context.Context, w io.Writer, r io.Reader, name string, sums *bytes.Buffer) error {
	h := sha256.New()
	if _, err := io.Copy(io.MultiWriter(w, h), offlineReader{ctx, r}); err != nil {
		return err
	}
	fmt.Fprintf(sums, "%x  %s\n", h.Sum(nil), name)
	return nil
}
func offlineFiles(p OfflinePackage) []string {
	names := []string{"manifest.json", "workspace.json", "profiles.json", "environments.json"}
	for _, o := range p.Objects {
		if o.Parent != o.Commit {
			names = append(names, o.name())
		}
	}
	sort.Strings(names)
	return names
}
func writeOffline(ctx context.Context, out, scratch string, p OfflinePackage, docs map[string][]byte, verify func(string) error) error {
	f, err := os.CreateTemp(scratch, "*.warigari")
	if err != nil {
		return err
	}
	defer f.Close()
	z := zip.NewWriter(f)
	var sums bytes.Buffer
	for _, name := range offlineFiles(p) {
		w, err := z.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err != nil {
			return err
		}
		if raw, ok := docs[name]; ok {
			err = offlineCopy(ctx, w, bytes.NewReader(raw), name, &sums)
		} else {
			src, e := os.Open(filepath.Join(scratch, filepath.Base(name)))
			if e != nil {
				return e
			}
			err = offlineCopy(ctx, w, src, name, &sums)
			src.Close()
		}
		if err != nil {
			return err
		}
	}
	w, err := z.CreateHeader(&zip.FileHeader{Name: "SHA256SUMS", Method: zip.Store})
	if err != nil {
		return err
	}
	if _, err = w.Write(sums.Bytes()); err != nil {
		return err
	}
	if err = z.Close(); err != nil {
		return err
	}
	if err = verify(f.Name()); err != nil {
		return err
	}
	if _, err = f.Seek(0, 0); err != nil {
		return err
	}
	return offlineOutput(ctx, out, f)
}
func offlineOutput(ctx context.Context, path string, src io.Reader) error {
	dst, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = io.Copy(dst, offlineReader{ctx, src})
	closeErr := dst.Close()
	if err != nil {
		return err
	}
	return closeErr
}

func (s *Store) readOffline(ctx context.Context, scratch, path string, base *OfflinePackage) (OfflinePackage, error) {
	var p OfflinePackage
	z, err := zip.OpenReader(path)
	if errors.Is(err, zip.ErrFormat) || errors.Is(err, zip.ErrInsecurePath) {
		if z != nil {
			z.Close()
		}
		return p, offlineInvalid()
	}
	if err != nil {
		return p, err
	}
	defer z.Close()
	files := map[string]*zip.File{}
	for _, f := range z.File {
		if files[f.Name] != nil || !f.Mode().IsRegular() || f.Method != zip.Store || f.CompressedSize64 != f.UncompressedSize64 {
			return p, offlineInvalid()
		}
		files[f.Name] = f
	}
	docs := map[string][]byte{}
	for _, name := range []string{"manifest.json", "workspace.json", "profiles.json", "environments.json", "SHA256SUMS"} {
		f := files[name]
		if f == nil || f.UncompressedSize64 > domain.MaxDocumentBytes {
			return p, offlineInvalid()
		}
		r, e := f.Open()
		if e != nil {
			return p, e
		}
		docs[name], e = io.ReadAll(r)
		r.Close()
		if e != nil {
			return p, offlineInvalid()
		}
	}
	p, err = s.decodeOffline(docs)
	if err != nil {
		return p, err
	}
	if p.Base != "" && (base == nil || base.Review != p.Base) {
		return p, domain.Fail("PLAN_BLOCKED", "Provide the matching full package with --base or request a full export.")
	}
	if p.Base == "" && base != nil && base.Review != "" {
		return p, offlineInvalid()
	}
	dir, err := os.MkdirTemp(scratch, "verify-*")
	if err != nil {
		return p, err
	}
	var sums bytes.Buffer
	names := offlineFiles(p)
	if len(files) != len(names)+1 {
		return p, offlineInvalid()
	}
	for _, name := range names {
		f := files[name]
		if f == nil {
			return p, offlineInvalid()
		}
		if raw, ok := docs[name]; ok {
			err = offlineCopy(ctx, io.Discard, bytes.NewReader(raw), name, &sums)
		} else {
			r, e := f.Open()
			if e != nil {
				return p, e
			}
			dst, e := os.Create(filepath.Join(dir, filepath.Base(name)))
			if e != nil {
				r.Close()
				return p, e
			}
			err = offlineCopy(ctx, dst, r, name, &sums)
			r.Close()
			if e = dst.Close(); e != nil {
				return p, e
			}
		}
		if err != nil {
			return p, err
		}
	}
	if !bytes.Equal(sums.Bytes(), docs["SHA256SUMS"]) {
		return p, offlineInvalid()
	}
	p.Review = domain.Digest(sums.Bytes())
	p.seeds = map[string]string{}
	git := s.gitClient().Git
	for _, o := range p.Objects {
		seed, err := os.MkdirTemp(dir, "seed-*")
		if err != nil {
			return p, err
		}
		format := "sha1"
		if len(o.Commit) == 64 {
			format = "sha256"
		}
		if _, err = git(ctx, seed, "init", "--bare", "--template=", "--object-format="+format); err != nil {
			return p, err
		}
		if o.Parent != "" {
			key := o.Remote + "@" + o.Parent
			parent := p.seeds[key]
			if parent == "" && base != nil {
				parent = base.seeds[key]
			}
			if parent == "" {
				return p, offlineInvalid()
			}
			if o.Parent == o.Commit {
				p.seeds[o.key()] = parent
				continue
			}
			if _, err = git(ctx, seed, "fetch", "--no-tags", "--no-recurse-submodules", "--", parent, "HEAD:refs/warigari/base"); err != nil {
				return p, err
			}
		}
		bundle := filepath.Join(dir, filepath.Base(o.name()))
		if _, err = git(ctx, seed, "bundle", "verify", bundle); err != nil {
			return p, offlineInvalid()
		}
		if _, err = git(ctx, seed, "fetch", "--no-tags", "--no-recurse-submodules", "--", bundle, "HEAD"); err != nil {
			return p, offlineInvalid()
		}
		// A local clone copies every seed branch as an origin tracking ref.
		// Keep prerequisites outside refs/heads and expose only the detached pin.
		if _, err = git(ctx, seed, "update-ref", "--no-deref", "HEAD", "FETCH_HEAD"); err != nil {
			return p, err
		}
		head, err := git(ctx, seed, "rev-parse", "--verify", "HEAD^{commit}")
		if err != nil || strings.TrimSpace(string(head)) != o.Commit {
			return p, offlineInvalid()
		}
		if _, err = git(ctx, seed, "fsck", "--full", "--no-dangling"); err != nil {
			return p, offlineInvalid()
		}
		p.seeds[o.key()] = seed
	}
	return p, nil
}

func (s *Store) OpenOffline(ctx context.Context, file, base string, run func(context.Context, OfflinePackage) error) error {
	ctx = gitclient.Offline(ctx)
	scratch, err := os.MkdirTemp("", "wrgr-import-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(scratch)
	var prior OfflinePackage
	if base != "" {
		prior, err = s.readOffline(ctx, scratch, base, nil)
		if err != nil {
			return err
		}
	}
	p, err := s.readOffline(ctx, scratch, file, &prior)
	if err != nil {
		return err
	}
	return run(ctx, p)
}
func (s *Store) ImportOffline(ctx context.Context, p OfflinePackage, review string) (domain.WorkspaceImportReview, error) {
	return s.importWorkspace(ctx, p.workspace, p.Review, review)
}
