// Package fileops provides rooted, no-replace primitives and bounded observations.
package fileops

import (
	"context"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"warigari/internal/adapters/discovery"
	"warigari/internal/domain"
)

func Relative(value string, internal bool) error {
	if value == "" || value == "." || path.Clean(value) != value || !filepath.IsLocal(filepath.FromSlash(value)) || strings.ContainsAny(value, "\\\x00\r\n") {
		return domain.Fail("PATH_INVALID", "A file operation requires a non-root relative path.")
	}
	for _, part := range strings.Split(value, "/") {
		if part == "." || part == ".." || domain.Fold(part) == ".git" || (!internal && domain.Fold(part) == ".warigari") {
			return domain.Fail("PATH_INVALID", "Administrative paths and traversal are not project targets.")
		}
	}
	return nil
}
func ID(root *os.Root, p string) (string, error) {
	if err := discovery.NoLinks(root, p, true); err != nil {
		return "", err
	}
	return discovery.Identity(filepath.Join(root.Name(), filepath.FromSlash(p)))
}
func Volume(id string) string { return strings.SplitN(id, ":", 2)[0] }

// Parent handles stay anchored across a concurrent ancestor-link replacement.
func Move(root *os.Root, from, to, identity string, parents ...map[string]string) error {
	if err := Relative(from, true); err != nil {
		return err
	}
	if err := Relative(to, true); err != nil {
		return err
	}
	if err := discovery.NoLinks(root, path.Dir(from), true); err != nil {
		return domain.Fail("PLAN_STALE", "The source parent is unavailable or linked.")
	}
	if err := discovery.NoLinks(root, path.Dir(to), true); err != nil {
		return domain.Fail("PLAN_STALE", "The destination parent is unavailable or linked.")
	}
	source, err := root.OpenRoot(filepath.FromSlash(path.Dir(from)))
	if err != nil {
		return err
	}
	defer source.Close()
	target, err := root.OpenRoot(filepath.FromSlash(path.Dir(to)))
	if err != nil {
		return err
	}
	defer target.Close()
	if len(parents) > 0 {
		for p, r := range map[string]*os.Root{path.Dir(from): source, path.Dir(to): target} {
			expected, ok := parents[0][p]
			actual, e := ID(r, ".")
			if !ok || e != nil || actual != expected {
				return domain.Fail("PLAN_STALE", "A parent handle does not match the recorded directory.")
			}
		}
	}
	return moveDirectory(source, path.Base(from), target, path.Base(to), identity)
}

// InstallGitDirectory places previously staged Git metadata without replacing
// an existing checkout. The caller supplies rooted staging and project handles.
func InstallGitDirectory(source, target *os.Root, identity string) error {
	return moveDirectory(source, ".git", target, ".git", identity)
}

func moveDirectory(source *os.Root, from string, target *os.Root, to, identity string) error {
	actual, err := ID(source, from)
	if err != nil || actual != identity {
		return domain.Fail("PLAN_STALE", "The source directory identity changed.")
	}
	err = renameExclusive(source, from, target, to, identity)
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return domain.Fail("PATH_CONFLICT", "The destination is occupied. Nothing was overwritten.")
		}
		var fault *domain.Fault
		if errors.As(err, &fault) {
			return err
		}
		return domain.Fail("PRECONDITION_FAILED", "The native no-replace move failed. Cross-volume copying and replacement are never used.")
	}
	return nil
}

type Observation struct {
	Identity     string
	Evidence     string
	Repositories int
}

var opaqueRepoDirectories = map[string]bool{
	"node_modules": true,
	"vendor":       true,
	".venv":        true,
	"venv":         true,
	"__pycache__":  true,
	".cache":       true,
	".svelte-kit":  true,
	".next":        true,
	".nuxt":        true,
	"dist":         true,
	"build":        true,
	"target":       true,
}

func Inspect(ctx context.Context, root *os.Root, start string) (Observation, error) {
	return inspect(ctx, root, start, false)
}

// InspectBinding preserves directory and Git evidence without charging ordinary
// worktree files against the structural inspection limit of a metadata-only bind.
func InspectBinding(ctx context.Context, root *os.Root, start string) (Observation, error) {
	return inspect(ctx, root, start, true)
}

func readInspectionEntries(ctx context.Context, f *os.File, remaining int, binding bool) ([]os.DirEntry, error) {
	var entries []os.DirEntry
	for {
		if ctx.Err() != nil {
			return nil, domain.Fail("CANCELLED", "File inspection was cancelled or reached its time limit.")
		}
		batch, err := f.ReadDir(512)
		if err != nil && !errors.Is(err, io.EOF) {
			return nil, err
		}
		for _, entry := range batch {
			if binding && entry.Type().IsRegular() && domain.Fold(entry.Name()) != ".warigari" {
				continue
			}
			if len(entries) >= remaining {
				return nil, domain.Fail("PRECONDITION_FAILED", "The selected tree exceeds its 20,000-entry inspection limit.")
			}
			entries = append(entries, entry)
		}
		if errors.Is(err, io.EOF) {
			return entries, nil
		}
	}
}

func inspect(ctx context.Context, root *os.Root, start string, binding bool) (Observation, error) {
	if err := Relative(start, true); err != nil {
		return Observation{}, err
	}
	identity, err := ID(root, start)
	if err != nil {
		return Observation{}, domain.Fail("RESOURCE_NOT_FOUND", "The selected directory is missing or linked.")
	}
	type item struct {
		path   string
		inRepo bool
	}
	facts := []string{identity}
	queue := []item{{path: start, inRepo: false}}
	entries := 0
	repositories := 0
	for len(queue) > 0 {
		if ctx.Err() != nil {
			return Observation{}, domain.Fail("CANCELLED", "File inspection was cancelled or reached its time limit.")
		}
		current := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		p := current.path
		relative := strings.TrimPrefix(strings.TrimPrefix(p, start), "/")
		if len(strings.Split(relative, "/")) > 64 {
			return Observation{}, domain.Fail("PRECONDITION_FAILED", "The selected tree exceeds the 64-level inspection limit.")
		}
		id, err := ID(root, p)
		if err != nil {
			return Observation{}, domain.Fail("PLAN_STALE", "A directory changed or became linked during inspection.")
		}
		if Volume(id) != Volume(identity) {
			return Observation{}, domain.Fail("PRECONDITION_FAILED", "Nested volumes cannot be relocated automatically.")
		}
		facts = append(facts, relative, id)
		observed, err := discovery.Observe(ctx, root, p)
		if err != nil {
			return Observation{}, domain.Fail("PRECONDITION_FAILED", "The selected tree could not be inspected safely.")
		}
		inRepo := current.inRepo
		if observed.Kind == "repository" {
			ordinary := observed.Registerable && (observed.Structure == "github" || observed.Structure == "gitlab" ||
				observed.Structure == "local-only" || observed.Structure == "unsupported-remote")
			legacyGitLab := len(observed.GitLabChoices()) > 0 && observed.MatchesGitHub(nil)
			if !ordinary && !legacyGitLab {
				return Observation{}, domain.Fail("GIT_STRUCTURE_UNSUPPORTED", "Special or unrecognized Git structures require manual inspection.")
			}
			inRepo = true
			repositories++
			facts = append(facts, observed.Evidence)
			marker, err := FirstGitMarker(root, p)
			switch marker {
			case GitOperationMarker:
				if err != nil {
					return Observation{}, domain.Fail("IO_FAILED", "Git operation markers cannot be inspected.")
				}
				return Observation{}, domain.Fail("GIT_IN_PROGRESS", "Known Git locks or an in-progress Git operation block relocation.")
			case GitLayoutMarker:
				if err != nil {
					return Observation{}, err
				}
				return Observation{}, domain.Fail("GIT_STRUCTURE_UNSUPPORTED", "Worktrees, submodule administration, or external object directories block automatic relocation.")
			}
			// Ref locks may be below refs/heads or refs/remotes.
			refs := []string{path.Join(p, ".git/refs")}
			for len(refs) > 0 {
				r := refs[len(refs)-1]
				refs = refs[:len(refs)-1]
				if err := discovery.NoLinks(root, r, true); err != nil {
					return Observation{}, domain.Fail("GIT_STRUCTURE_UNSUPPORTED", "Linked Git refs are not supported.")
				}
				f, e := root.Open(filepath.FromSlash(r))
				if e != nil {
					return Observation{}, e
				}
				batch, e := f.ReadDir(20001)
				_ = f.Close()
				entries += len(batch)
				if e != nil && !errors.Is(e, io.EOF) && len(batch) == 0 {
					return Observation{}, e
				}
				if entries > 20000 {
					return Observation{}, domain.Fail("PRECONDITION_FAILED", "The selected tree exceeds its 20,000-entry inspection limit.")
				}
				for _, entry := range batch {
					if strings.HasSuffix(entry.Name(), ".lock") {
						return Observation{}, domain.Fail("GIT_IN_PROGRESS", "A Git ref lock blocks relocation.")
					}
					if entry.IsDir() {
						refs = append(refs, path.Join(r, entry.Name()))
					}
					if entry.Type()&os.ModeSymlink != 0 {
						return Observation{}, domain.Fail("GIT_STRUCTURE_UNSUPPORTED", "Linked Git refs are not supported.")
					}
				}
			}
		}
		f, err := root.Open(filepath.FromSlash(p))
		if err != nil {
			return Observation{}, err
		}
		batch, err := readInspectionEntries(ctx, f, 20000-entries, binding && inRepo)
		_ = f.Close()
		if err != nil {
			return Observation{}, err
		}
		entries += len(batch)
		sort.Slice(batch, func(i, j int) bool { return batch[i].Name() < batch[j].Name() })
		for _, entry := range batch {
			child := path.Join(p, entry.Name())
			if entry.Name() == ".git" {
				continue
			}
			if domain.Fold(entry.Name()) == ".warigari" {
				return Observation{}, domain.Fail("PRECONDITION_FAILED", "A nested Warigari recovery area cannot be relocated.")
			}
			if entry.Type()&os.ModeSymlink != 0 {
				facts = append(facts, strings.TrimPrefix(child, start), "opaque-link")
				continue
			}
			if entry.IsDir() {
				if inRepo && opaqueRepoDirectories[domain.Fold(entry.Name())] {
					childID, err := ID(root, child)
					if err != nil {
						return Observation{}, domain.Fail("PLAN_STALE", "A directory changed or became linked during inspection.")
					}
					if Volume(childID) != Volume(identity) {
						return Observation{}, domain.Fail("PRECONDITION_FAILED", "Nested volumes cannot be relocated automatically.")
					}
					facts = append(facts, strings.TrimPrefix(child, start), childID, "opaque-cache")
					continue
				}
				queue = append(queue, item{path: child, inRepo: inRepo})
			}
		}
	}
	return Observation{identity, domain.Hash(facts), repositories}, nil
}
