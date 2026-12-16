package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"warigari/internal/domain"
)

type EditorFolder struct {
	Path string `json:"path"`
}
type EditorWorkspace struct {
	Folders []EditorFolder `json:"folders"`
}

// Use only verified local bindings. No portable paths, tasks, extension
// recommendations or environment values are imported into the editor.
func (s *Store) EditorWorkspace(ctx context.Context, profile, output string) (EditorWorkspace, error) {
	var out EditorWorkspace
	review, err := s.reviewRestoreProfile(ctx, profile, true)
	if err != nil {
		return out, err
	}
	view, err := s.Load(ctx)
	if err != nil {
		return out, err
	}
	for _, row := range review.Rows {
		_, local := view.Snapshot.Find(row.WorkspaceID)
		if row.Action != "reuse" || row.checkout == nil || row.checkout.head != row.Commit || local == nil {
			return out, domain.Fail("PLAN_BLOCKED", "Restore and verify all profile checkouts before exporting.")
		}
		root, err := restoreRoot(local, s.Directory)
		if err != nil {
			return out, err
		}
		bound := binding(local, row.PlacementID)
		valid := bound != nil && !bound.Orphaned && bound.ActualPath == row.Path && matchesDirectoryDigest(bound, row.DirectoryID) && placementIdentityVerified(root, bound)
		path := filepath.Join(root.Name(), filepath.FromSlash(row.Path))
		root.Close()
		if !valid {
			return out, domain.Fail("PLAN_STALE", "A project binding changed during export.")
		}
		out.Folders = append(out.Folders, EditorFolder{path})
	}
	if len(out.Folders) == 0 || !filepath.IsAbs(output) || !strings.HasSuffix(output, ".code-workspace") {
		return out, domain.Fail("INVALID_ARGUMENT", "Select a populated profile and a new absolute .code-workspace path.")
	}
	parent, _, err := VerifyRoot(filepath.Dir(output), s.Directory, nil)
	if err != nil {
		return out, err
	}
	if err = ctx.Err(); err != nil {
		return out, err
	}
	data, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return out, err
	}
	return out, offlineOutput(ctx, filepath.Join(parent, filepath.Base(output)), bytes.NewReader(data))
}
