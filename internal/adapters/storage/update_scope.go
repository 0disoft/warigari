package storage

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"

	"warigari/internal/adapters/fileops"
	"warigari/internal/domain"
)

// UpdateScope describes local checkout evidence only. It never selects Git targets.
type UpdateScope struct {
	WorkspaceID string         `json:"workspaceId"`
	Total       int            `json:"total"`
	Linked      int            `json:"linked"`
	Unlinked    int            `json:"unlinked"`
	Excluded    int            `json:"excluded"`
	Review      int            `json:"review"`
	Projects    []ScopeProject `json:"projects"`
}
type ScopeProject struct {
	ID     string `json:"repositoryId"`
	Path   string `json:"path"`
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
}

func (s *Store) WorkspaceUpdateScope(ctx context.Context, ws string) (UpdateScope, error) {
	var out UpdateScope
	v, err := s.healthView(ctx)
	if err != nil {
		return out, err
	}
	w, l := v.Snapshot.Find(ws)
	if w == nil {
		return out, domain.Fail("RESOURCE_NOT_FOUND", "The workspace was not found.")
	}
	p, err := s.policy(v)
	if err != nil {
		return out, err
	}
	data, err := os.OpenRoot(s.Directory)
	if err != nil {
		return out, err
	}
	defer data.Close()
	var root *os.Root
	if l != nil && filepath.IsAbs(l.Root) {
		root, err = os.OpenRoot(l.Root)
		if err == nil {
			defer root.Close()
		}
	}
	out, err = s.classifyScope(ctx, data, root, w, l, p)
	if err != nil {
		return UpdateScope{}, err
	}
	latest, err := s.healthView(ctx)
	if err != nil {
		return UpdateScope{}, err
	}
	current, err := s.policy(latest)
	if err != nil {
		return UpdateScope{}, err
	}
	if domain.Hash(latest.Digest) != domain.Hash(v.Digest) || current.Revision != p.Revision {
		return UpdateScope{}, domain.Fail("PLAN_STALE", "The workspace changed during inspection. Check again.")
	}
	return out, nil
}

func (s *Store) classifyScope(ctx context.Context, data, root *os.Root, w *domain.Workspace, l *domain.LocalWorkspace, p placementPolicy) (UpdateScope, error) {
	out := UpdateScope{WorkspaceID: w.ID, Total: len(w.Repositories), Projects: make([]ScopeProject, 0, len(w.Repositories))}
	paths, bound, omitted := domain.WorkspacePaths(*w), bindingsByID(l), p.omitted(w, l)
	for _, repo := range w.Repositories {
		if ctx.Err() != nil {
			return UpdateScope{}, domain.Fail("CANCELLED", "Workspace inspection was cancelled.")
		}
		row := ScopeProject{ID: repo.ID, Path: paths[repo.ID]}
		b := bound[repo.ID]
		switch {
		case omitted[repo.ID] != "":
			row.State = "excluded"
			out.Excluded++
		case b == nil:
			row.State = "unlinked"
			out.Unlinked++
		default:
			row.Path = b.ActualPath
			row.Reason = s.checkoutHold(ctx, data, root, b, repo)
			if row.Reason != "" {
				row.State = "review"
				out.Review++
			} else {
				row.State = "linked"
				out.Linked++
			}
		}
		out.Projects = append(out.Projects, row)
	}
	if ctx.Err() != nil {
		return UpdateScope{}, domain.Fail("CANCELLED", "Workspace inspection was cancelled.")
	}
	return out, nil
}

func (s *Store) checkoutHold(ctx context.Context, data, root *os.Root, b *domain.Binding, repo domain.Repository) string {
	if root == nil || b.Kind != "repository" || b.Orphaned || fileops.Relative(b.ActualPath, false) != nil {
		return "unverified"
	}
	source, err := repositorySource(data, repo)
	if err != nil {
		return "unverified"
	}
	identity, err := fileops.ID(root, b.ActualPath)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) && source.Origin != nil {
			return "missing"
		}
		return "unverified"
	}
	if !matchesNativeDirectoryIdentity(b, identity) {
		return "unverified"
	}
	admin, err := root.Lstat(filepath.FromSlash(path.Join(b.ActualPath, ".git")))
	if err != nil || admin.Mode()&os.ModeSymlink != 0 {
		return "unverified"
	}
	if admin.IsDir() {
		marker, err := fileops.FirstGitMarker(root, b.ActualPath)
		if err != nil {
			return "unverified"
		}
		switch marker {
		case fileops.GitOperationMarker:
			return "operation"
		case fileops.GitLayoutMarker:
			return "layout"
		}
	} else if !admin.Mode().IsRegular() {
		return "unverified"
	}
	seen, ok := observeCheckout(ctx, root, b.ActualPath, repo, gitLabProject(source.Origin), &s.restoreGitConfig)
	switch seen.Structure {
	case "separate-git-dir", "linked-worktree", "submodule", "special-config":
		return "layout"
	}
	if !ok || !matchesDirectoryDigest(b, seen.DirectoryIdentity) {
		return "unverified"
	}
	return ""
}
