package storage

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"warigari/internal/domain"
)

type RuntimeEntry struct {
	Tool    string `json:"tool"`
	Version string `json:"version"`
	State   string `json:"state"`
	Bytes   int64  `json:"bytes"`
}
type RuntimeInventory struct {
	Entries     []RuntimeEntry `json:"entries"`
	UnusedBytes int64          `json:"unusedBytes"`
	Complete    bool           `json:"complete"`
}

// Count logical file sizes only. Never follow links or delete installations.
// A version satisfying any checked-out project's range is conservatively retained.
func (s *Store) RuntimeInventory(ctx context.Context, tools EnvironmentTools) (RuntimeInventory, error) {
	out := RuntimeInventory{Entries: []RuntimeEntry{}, Complete: true}
	v, err := s.healthView(ctx)
	if err != nil {
		return out, err
	}
	root, err := os.OpenRoot(s.Directory)
	if errors.Is(err, os.ErrNotExist) {
		return out, nil
	}
	if err != nil {
		return out, err
	}
	defer root.Close()
	for _, tool := range []string{"node", "python", "go", "bun"} {
		base := filepath.Join("runtimes", "installs", tool)
		dir, err := root.OpenRoot(base)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return out, err
		}
		entries, err := fs.ReadDir(dir.FS(), ".")
		if err != nil {
			dir.Close()
			return out, err
		}
		for _, entry := range entries {
			if !entry.IsDir() || !exactVersion(entry.Name()) {
				continue
			}
			row := RuntimeEntry{Tool: tool, Version: entry.Name(), State: "unused"}
			err := fs.WalkDir(dir.FS(), entry.Name(), func(_ string, d fs.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if ctx.Err() != nil {
					return ctx.Err()
				}
				if d.Type().IsRegular() {
					info, err := d.Info()
					if err != nil {
						return err
					}
					row.Bytes += info.Size()
				}
				return nil
			})
			if err != nil {
				dir.Close()
				return out, err
			}
			out.Entries = append(out.Entries, row)
		}
		dir.Close()
	}
	if len(out.Entries) == 0 {
		return out, nil
	}
	for _, w := range v.Snapshot.Catalog.Workspaces {
		_, local := v.Snapshot.Find(w.ID)
		if local == nil {
			continue
		}
		bindings := bindingsByID(local)
		var ids []string
		for _, repo := range w.Repositories {
			if b := bindings[repo.ID]; b != nil && !b.Orphaned && b.ActualPath != "" {
				ids = append(ids, repo.ID)
			}
		}
		if len(ids) == 0 {
			continue
		}
		checks, err := s.WorkspaceReadinessWithVersions(ctx, w.ID, ids, nil, tools.Available, tools.Lookup, nil)
		if err != nil {
			return out, err
		}
		for _, row := range checks.Projects {
			if row.Environment == nil || row.Environment.State != "inspected" {
				out.Complete = false
				continue
			}
			for _, source := range row.Environment.Sources {
				if source.State == "review" || source.State == "unavailable" {
					out.Complete = false
				}
			}
			for _, group := range RuntimeGroups([]ProjectReadiness{row}) {
				for i, e := range out.Entries {
					if group.Tool != e.Tool {
						continue
					}
					if group.State != "compatible" {
						out.Complete = false
						continue
					}
					if satisfiesGroup(group, e.Version) {
						out.Entries[i].State = "referenced"
					}
				}
			}
		}
	}
	latest, err := s.healthView(ctx)
	if err != nil {
		return out, err
	}
	if domain.Hash(v.Digest) != domain.Hash(latest.Digest) {
		return out, domain.Fail("PLAN_STALE", "Workspace metadata changed during runtime inventory.")
	}
	for i, e := range out.Entries {
		if e.State == "unused" {
			if out.Complete {
				out.UnusedBytes += e.Bytes
			} else {
				out.Entries[i].State = "unknown"
			}
		}
	}
	return out, nil
}
