package storage

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"warigari/internal/adapters/gitremote"
	"warigari/internal/domain"
)

const DefaultRestoreNetworkLimit = 2
const MaxRestoreNetworkLimit = 8

type profileTraffic struct {
	PackBytes int64 `json:"packBytes"`
	Prepared  int   `json:"preparedSources"`
}
type profileTrafficKey struct{}

// Measure retained Git pack files, not protocol overhead or loose objects.
func measurePacks(dir string) int64 {
	entries, _ := os.ReadDir(dir)
	var size int64
	for _, entry := range entries {
		if !strings.HasSuffix(entry.Name(), ".pack") {
			continue
		}
		if info, err := entry.Info(); err == nil && info.Mode().IsRegular() {
			size += info.Size()
		}
	}
	return size
}

func networkPool(rows []RestoreProfileRow, limit int) *profileObjectPool {
	if os.Getenv("WARIGARI_RESTORE_SHARE_OBJECTS") == "0" {
		return nil
	}
	if limit <= 1 {
		return newProfileObjectPool(rows)
	}
	return profileGroups(rows, true)
}

// Reduce speculative work after a failed seed. Recover one slot per
// fully successful window, always respecting the reviewed network cap.
func nextWindow(current, limit, attempted, prepared int) int {
	if attempted == 0 {
		return current
	}
	if prepared < attempted {
		return min(limit, max(2, current/2))
	}
	return min(limit, current+1)
}

// Each worker owns a distinct immutable source and a private scratch directory.
// Join before the approved worker can publish files or checkpoint metadata.
func (s *Store) prepareProfileWindow(ctx context.Context, p *profileObjectPool, rows []RestoreProfileRow, limit int, traffic *profileTraffic) {
	capLimit := limit
	if p != nil && p.window > 0 {
		limit = min(limit, p.window)
	}
	if p == nil || limit < 2 || p.active >= limit {
		return
	}
	first := p.groups[rows[0].PlacementID]
	if first == nil || first.attempted {
		return
	}
	type task struct {
		group     *profileObjectGroup
		workspace string
	}
	var window []task
	seen := map[string]bool{}
	for _, row := range rows {
		if row.Action != "clone" {
			break
		}
		g := p.groups[row.PlacementID]
		if g == nil || seen[g.source.origin] || g.attempted {
			continue
		}
		seen[g.source.origin] = true
		window = append(window, task{g, row.WorkspaceID})
		if len(window) >= limit-p.active {
			break
		}
	}
	if len(window) < 2 {
		return
	}
	view, err := s.healthView(ctx)
	if err != nil {
		return
	}
	var workers sync.WaitGroup
	for _, job := range window {
		_, local := view.Snapshot.Find(job.workspace)
		if local == nil || local.Root == "" {
			continue
		}
		workers.Go(func() {
			if ctx.Err() != nil {
				return
			}
			g := job.group
			origin := gitremote.ProjectURL(gitremote.ParseKey(g.source.origin), "https")
			upstream := gitremote.ProjectURL(gitremote.ParseKey(g.source.upstream), "https")
			if origin == "" || g.source.upstream != "" && upstream == "" {
				return
			}
			scope := s.sharedCloneScope(ctx, local.Root, origin, upstream)
			if scope == "" || ctx.Err() != nil {
				return
			}
			s.seedProfileObjects(ctx, &profileObjectPool{}, g, scope, origin, upstream)
		})
	}
	workers.Wait()
	attempted, prepared := 0, 0
	for _, job := range window {
		if job.group.attempted {
			attempted++
		}
		if dir := job.group.seed; dir != "" {
			prepared++
			p.active++
			traffic.Prepared++
			traffic.PackBytes += measurePacks(filepath.Join(dir, "objects", "pack"))
		}
	}
	p.window = nextWindow(limit, capLimit, attempted, prepared)
}

func (s *Store) RunRestoreProfile(ctx context.Context, id, approved string) (RestoreProfileRun, error) {
	return s.RunRestoreProfileWithLimit(ctx, id, approved, DefaultRestoreNetworkLimit)
}
func networkLimit(limit int) (int, error) {
	if limit == 0 {
		return DefaultRestoreNetworkLimit, nil
	}
	if limit < 1 || limit > MaxRestoreNetworkLimit {
		return 0, domain.Fail("INVALID_ARGUMENT", "Choose a network limit from 1 to 8.")
	}
	return limit, nil
}
