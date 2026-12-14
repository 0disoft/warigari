package storage

import (
	"context"
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"warigari/internal/adapters/gitclient"
	"warigari/internal/adapters/gitremote"
	"warigari/internal/domain"
)

type OfflineManifest struct {
	Format  string          `json:"format"`
	Version int             `json:"schemaVersion"`
	Base    string          `json:"base,omitempty"`
	Pins    RestoreManifest `json:"pins"`
	Objects []OfflineObject `json:"objects"`
}
type OfflineObject struct {
	Remote string `json:"remote"`
	Commit string `json:"commit"`
	Parent string `json:"parent,omitempty"`
}

func (o OfflineObject) key() string { return o.Remote + "@" + o.Commit }
func (o OfflineObject) name() string {
	return "repositories/" + strings.TrimPrefix(domain.Hash(o.key()), "sha256:") + ".bundle"
}

type OfflineEnvironment struct {
	Tools map[string]string `json:"runtimes"`
	Names []string          `json:"credentials"`
	Dirty *bool             `json:"dirty,omitempty"`
}
type OfflinePackage struct {
	OfflineManifest
	WorkspaceID  string                          `json:"workspaceId"`
	Profiles     []domain.RestoreProfileRevision `json:"profiles"`
	Environments map[string]OfflineEnvironment   `json:"environments"`
	Review       string                          `json:"review"`
	Estimated    int64                           `json:"estimatedObjectBytes"`
	Written      bool                            `json:"written,omitempty"`
	workspace    domain.Workspace
	seeds        map[string]string
}

func offlineInvalid() error {
	return domain.Fail("SCHEMA_INVALID", "Invalid offline package, checksum or commit history. Obtain a verified full export.")
}

// Older packages may also contain the ambient version under the declaration
// alias. A managed version recorded under the executable name takes precedence.
func (e OfflineEnvironment) normalizedRuntimes() OfflineEnvironment {
	for _, alias := range []string{"nodejs", "golang"} {
		if _, ok := e.Tools[alias]; !ok {
			continue
		}
		e.Tools = maps.Clone(e.Tools)
		name := projectCommands[alias]
		if e.Tools[name] == "" {
			e.Tools[name] = e.Tools[alias]
		}
		delete(e.Tools, alias)
	}
	return e
}
func offlineEnvironment(r EnvironmentReport) map[string]OfflineEnvironment {
	result := map[string]OfflineEnvironment{}
	for i, p := range r.Readiness.Projects {
		e := OfflineEnvironment{Tools: map[string]string{}, Dirty: r.Checks[i].Dirty}
		if p.Environment != nil {
			e.Names = p.Environment.Names
			for _, src := range p.Environment.Sources {
				for _, tool := range src.Tools {
					v := ""
					if tool.VersionCheck != nil && exactVersion(tool.VersionCheck.Installed) {
						v = tool.VersionCheck.Installed
					}
					if v != "" || e.Tools[tool.Name] == "" {
						e.Tools[tool.Name] = v
					}
				}
			}
		}
		for j, g := range r.Groups {
			if slices.Contains(g.Projects, p.ID) && r.Actions[j].State == "managed" {
				e.Tools[g.Tool] = r.Actions[j].Version
			}
		}
		result[p.ID] = e.normalizedRuntimes()
	}
	return result
}
func offlineRemote(repo domain.Repository) string {
	if repo.Source != nil {
		return gitremote.ProjectKey(repo.Source.Origin)
	}
	return gitremote.Key(repo.GitHub, "")
}
func pinID(pin RestorePin) string {
	if pin.PlacementID != "" {
		return pin.PlacementID
	}
	return pin.RepositoryID
}
func (s *Store) ExportOffline(ctx context.Context, ws string, ids []string, out, base, review string, tools EnvironmentTools) (OfflinePackage, error) {
	ctx = gitclient.Offline(ctx)
	p := OfflinePackage{OfflineManifest: OfflineManifest{Format: "warigari.offline", Version: 1}, WorkspaceID: ws, Profiles: []domain.RestoreProfileRevision{}}
	if len(ids) == 0 {
		return p, domain.Fail("INVALID_ARGUMENT", "Select at least one repository.")
	}
	scratch, err := os.MkdirTemp("", "wrgr-export-*")
	if err != nil {
		return p, err
	}
	defer os.RemoveAll(scratch)
	var prior OfflinePackage
	if base != "" {
		prior, err = s.readOffline(ctx, scratch, base, nil)
		if err != nil {
			return p, err
		}
		if prior.WorkspaceID != ws {
			return p, offlineInvalid()
		}
		p.Base = prior.Review
	}
	view, err := s.Load(ctx)
	if err != nil {
		return p, err
	}
	w, local := view.Snapshot.Find(ws)
	if w == nil {
		return p, domain.Fail("RESOURCE_NOT_FOUND", "Select an existing workspace.")
	}
	if local == nil || local.Root == "" {
		return p, domain.Fail("PLAN_BLOCKED", "Attach the workspace before exporting.")
	}
	root, err := restoreRoot(local, s.Directory)
	if err != nil {
		return p, err
	}
	defer root.Close()
	bindings := bindingsByID(local)
	selected := *w
	selected.Repositories = slices.DeleteFunc(slices.Clone(w.Repositories), func(r domain.Repository) bool { return !slices.Contains(ids, r.ID) })
	if len(selected.Repositories) != len(ids) {
		return p, domain.Fail("INVALID_ARGUMENT", "Select unique workspace repositories.")
	}
	parents := map[string]*string{}
	for _, category := range w.Categories {
		parents[category.ID] = category.ParentID
	}
	needed := map[string]bool{}
	for _, repo := range selected.Repositories {
		for id := repo.CategoryID; id != nil && !needed[*id]; id = parents[*id] {
			needed[*id] = true
		}
	}
	selected.Categories = slices.DeleteFunc(slices.Clone(w.Categories), func(c domain.Category) bool { return !needed[c.ID] })
	transfer, err := domain.ExportWorkspace(selected, "")
	if err != nil {
		return p, err
	}
	p.Pins = RestoreManifest{Format: restoreManifestFormat, Version: transfer.Version}
	paths := domain.WorkspacePaths(selected)
	report, err := s.Environment(ctx, ws, EnvironmentOptions{IDs: ids}, tools)
	if err != nil {
		return p, err
	}
	p.Environments = offlineEnvironment(report)
	heads := map[string]string{}
	for _, check := range report.Checks {
		heads[check.ID] = check.Head
	}
	for _, profile := range view.Snapshot.Catalog.Profiles {
		rev := profile.Current()
		rev.Entries = slices.DeleteFunc(slices.Clone(rev.Entries), func(e domain.RestoreProfileEntry) bool { return !slices.Contains(ids, e.PlacementID) })
		if len(rev.Entries) > 0 {
			p.Profiles = append(p.Profiles, rev)
		}
	}
	history := map[string][]string{}
	for _, o := range prior.Objects {
		history[o.Remote] = append(history[o.Remote], o.Commit)
	}
	dirs := map[string]string{}
	git := s.gitClient().Git
	for _, repo := range selected.Repositories {
		b := bindings[repo.ID]
		if b == nil || b.Orphaned || b.Kind != "repository" || !placementIdentityVerified(root, b) {
			return p, domain.Fail("BINDING_AMBIGUOUS", "Verify the selected project folder before export.")
		}
		dir := filepath.Join(root.Name(), filepath.FromSlash(b.ActualPath))
		o := OfflineObject{Remote: offlineRemote(repo), Commit: heads[repo.ID]}
		origin, err := git(ctx, dir, "config", "--local", "--get", "remote.origin.url")
		if err != nil || o.Remote == "" || !restoreCommit.MatchString(o.Commit) || gitremote.Key(gitremote.GitHubIdentity(string(origin)), gitremote.GitLabIdentity(string(origin))) != o.Remote {
			return p, domain.Fail("PLAN_BLOCKED", "Verify each selected checkout, HEAD and catalog origin before export.")
		}
		pin := RestorePin{RepositoryID: repo.ID, Path: paths[repo.ID], Remote: o.Remote, Revision: o.Commit}
		if repo.Source != nil {
			pin.RepositoryID = ""
			pin.PlacementID = repo.ID
			pin.SourceID = repo.Source.ID
		}
		p.Pins.Entries = append(p.Pins.Entries, pin)
		if dirs[o.key()] != "" {
			continue
		}
		dirs[o.key()] = dir

		if prior.seeds[o.key()] != "" {
			o.Parent = o.Commit
		} else {
			for _, old := range history[o.Remote] {
				if _, e := git(ctx, dir, "merge-base", "--is-ancestor", old, o.Commit); e == nil {
					o.Parent = old
					break
				}
			}
			args := []string{"rev-list", "--objects", "--disk-usage", o.Commit}
			if o.Parent != "" {
				args = append(args, "^"+o.Parent)
			}
			raw, e := git(ctx, dir, args...)
			if e != nil {
				return p, e
			}
			size, e := strconv.ParseInt(string(raw), 10, 64)
			if e != nil {
				return p, e
			}
			p.Estimated += size
		}
		history[o.Remote] = append(history[o.Remote], o.Commit)
		p.Objects = append(p.Objects, o)
	}
	docs := map[string][]byte{}
	for name, value := range map[string]any{"manifest.json": p.OfflineManifest, "workspace.json": transfer, "environments.json": p.Environments, "profiles.json": p.Profiles} {
		raw, e := json.Marshal(value)
		if e != nil {
			return p, e
		}
		docs[name] = raw
	}
	if _, err = s.decodeOffline(docs); err != nil {
		return p, err
	}
	if latest, e := s.bundleRevision(ctx); e != nil {
		return p, e
	} else if view.Digest == nil || *view.Digest != latest {
		return p, domain.Fail("PLAN_STALE", "Workspace changed during export.")
	}
	p.Review = domain.Hash(docs)
	if review == "" {
		return p, nil
	}
	if review != p.Review {
		return p, domain.Fail("PLAN_STALE", "Review the current export again.")
	}
	for _, o := range p.Objects {
		if o.Commit == o.Parent {
			continue
		}
		file := filepath.Join(scratch, filepath.Base(o.name()))
		args := []string{"bundle", "create", file, "HEAD"}
		if o.Parent != "" {
			args = append(args, "^"+o.Parent)
		}
		if _, err = git(ctx, dirs[o.key()], args...); err != nil {
			return p, err
		}
	}
	err = writeOffline(ctx, out, scratch, p, docs, func(path string) error {
		_, e := s.readOffline(ctx, scratch, path, &prior)
		return e
	})
	p.Written = err == nil
	return p, err
}
