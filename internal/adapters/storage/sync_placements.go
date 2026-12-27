package storage

import (
	"context"
	"maps"
	"os"
	"sort"
	"strings"
	"sync"

	"warigari/internal/domain"
)

const syncPlacementPageSize = 20

type SyncPlacementQuery struct {
	IncludeExcluded   bool     `json:"includeExcluded"`
	Search            string   `json:"search"`
	FilterWorkspaceID string   `json:"filterWorkspaceId"`
	Kind              string   `json:"kind"`
	Page              int      `json:"page"`
	Recorded          bool     `json:"recorded"`
	SummaryOnly       bool     `json:"summaryOnly"`
	EntityIDs         []string `json:"entityIds"`
}

type SyncPlacementRow struct {
	WorkspaceID string `json:"workspaceId"`
	EntityID    string `json:"entityId"`
	Kind        string `json:"kind"`
	DesiredPath string `json:"desiredPath"`
	Action      string `json:"action"`
	State       string `json:"state"`
	Batchable   bool   `json:"batchable"`
}

type SyncPlacementWorkspace struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

type SyncPlacementCounts struct {
	SyncPlacementWorkspace
	Pending  int `json:"pending"`
	Recorded int `json:"recorded"`
}

type SyncPlacementOrphan struct {
	WorkspaceID string         `json:"workspaceId"`
	Root        string         `json:"root"`
	Binding     domain.Binding `json:"binding"`
}

type SyncPlacementSummary struct {
	Connected              bool                     `json:"connected"`
	Configuration          *domain.Sync             `json:"configuration"`
	CatalogRevision        string                   `json:"catalogRevision"`
	LocalRevision          string                   `json:"localRevision"`
	Pending                int                      `json:"pending"`
	Recorded               int                      `json:"recorded"`
	PendingCategories      int                      `json:"pendingCategories"`
	Workspaces             []SyncPlacementCounts    `json:"workspaces"`
	UnconfiguredWorkspaces []SyncPlacementWorkspace `json:"unconfiguredWorkspaces"`
	OrphanBindings         []SyncPlacementOrphan    `json:"orphanBindings"`
}

type SyncPlacementPage struct {
	Page      int                `json:"page"`
	PageCount int                `json:"pageCount"`
	PageSize  int                `json:"pageSize"`
	Total     int                `json:"total"`
	Rows      []SyncPlacementRow `json:"rows"`
}

type SyncPlacementResult struct {
	Summary   SyncPlacementSummary `json:"summary"`
	Page      *SyncPlacementPage   `json:"page,omitempty"`
	Requested []SyncPlacementRow   `json:"requested"`
}

type indexedSyncPlacement struct {
	row     SyncPlacementRow
	binding *domain.Binding
	search  string
	depth   int
}

type syncPlacementIndex struct {
	summary           SyncPlacementSummary
	pending, recorded []indexedSyncPlacement
	byID              map[string]indexedSyncPlacement
	roots             map[string]string
}

type syncPlacementCache struct {
	mu             sync.Mutex
	digest         string
	policyRevision string
	gitlab         map[string]bool
	index          *syncPlacementIndex
}

func (c *syncPlacementCache) describe(view View, gitlab map[string]bool, policy placementPolicy) *syncPlacementIndex {
	if view.Digest == nil {
		return indexDevicePlacements(view.Snapshot, gitlab, policy)
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.index == nil || c.policyRevision != policy.Revision || c.digest != *view.Digest || !maps.Equal(c.gitlab, gitlab) {
		c.gitlab = gitlab
		c.index = indexDevicePlacements(view.Snapshot, gitlab, policy)
		c.policyRevision = policy.Revision
		c.digest = *view.Digest
	}
	return c.index
}

// Device mappings can change without changing the catalog or local revision.
func (s *Store) placementGitLabOrigins(view View) (map[string]bool, error) {
	if !view.Initialized {
		return nil, nil
	}
	data, err := os.OpenRoot(s.Directory)
	if err != nil {
		return nil, err
	}
	defer data.Close()
	available := map[string]bool{}
	for _, w := range view.Snapshot.Catalog.Workspaces {
		for _, repo := range w.Repositories {
			if repo.GitHub != nil {
				continue
			}
			project, err := gitLabForRepository(data, repo)
			if err != nil {
				if gitProblemCode(err) == "PLAN_BLOCKED" {
					continue
				}
				return nil, err
			}
			if project != "" {
				available[repo.ID] = true
			}
		}
	}
	return available, nil
}
func indexSyncPlacements(snapshot domain.Snapshot, gitlab map[string]bool) *syncPlacementIndex {
	return indexDevicePlacements(snapshot, gitlab, placementPolicy{})
}
func indexDevicePlacements(snapshot domain.Snapshot, gitlab map[string]bool, policy placementPolicy) *syncPlacementIndex {
	index := &syncPlacementIndex{
		summary: SyncPlacementSummary{
			Connected: snapshot.Local.Sync != nil, Configuration: snapshot.Local.Sync,
			CatalogRevision: snapshot.CatalogRevision(), LocalRevision: snapshot.Local.Revision,
			Workspaces: []SyncPlacementCounts{}, UnconfiguredWorkspaces: []SyncPlacementWorkspace{}, OrphanBindings: []SyncPlacementOrphan{},
		},
		byID: make(map[string]indexedSyncPlacement), roots: make(map[string]string),
	}
	locals := make(map[string]*domain.LocalWorkspace, len(snapshot.Local.Workspaces))
	for i := range snapshot.Local.Workspaces {
		local := &snapshot.Local.Workspaces[i]
		locals[local.WorkspaceID] = local
		for _, b := range local.Bindings {
			if b.Orphaned {
				index.summary.OrphanBindings = append(index.summary.OrphanBindings, SyncPlacementOrphan{local.WorkspaceID, local.Root, b})
			}
		}
	}
	for _, w := range snapshot.Catalog.Workspaces {
		workspace := SyncPlacementWorkspace{ID: w.ID, Name: w.Name}
		local := locals[w.ID]
		if local == nil {
			index.summary.UnconfiguredWorkspaces = append(index.summary.UnconfiguredWorkspaces, workspace)
			continue
		}
		index.roots[w.ID] = local.Root
		counts := SyncPlacementCounts{SyncPlacementWorkspace: workspace}
		paths, bindings := domain.WorkspacePaths(w), bindingsByID(local)
		omit := policy.omitted(&w, local)
		add := func(id, kind string, clonable bool) {
			if omit[id] != "" {
				return
			}
			b, desired := bindings[id], paths[id]
			row := SyncPlacementRow{WorkspaceID: w.ID, EntityID: id, Kind: kind, DesiredPath: desired, State: "pending"}
			switch {
			case kind == "category":
				row.Action, row.Batchable = "category.place", b == nil
			case b != nil:
				row.Action = "repo.place"
			case clonable:
				row.Action, row.Batchable = "repo.clone", true
			default:
				row.Action = "local-binding"
			}
			entry := indexedSyncPlacement{row: row, binding: b, search: strings.ToLower(desired), depth: strings.Count(desired, "/")}
			if hasRecordedPlacement(b, desired) && b.DirectoryIdentity != nil {
				entry.row.State = "recorded"
				counts.Recorded++
				index.recorded = append(index.recorded, entry)
			} else {
				counts.Pending++
				if kind == "category" {
					index.summary.PendingCategories++
				}
				index.pending = append(index.pending, entry)
			}
			index.byID[id] = entry
		}
		for _, category := range w.Categories {
			add(category.ID, "category", false)
		}
		for _, repo := range w.Repositories {
			add(repo.ID, "repository", repo.GitHub != nil || gitlab[repo.ID])
		}
		index.summary.Workspaces = append(index.summary.Workspaces, counts)
		index.summary.Pending += counts.Pending
		index.summary.Recorded += counts.Recorded
	}
	for _, entries := range [][]indexedSyncPlacement{index.pending, index.recorded} {
		sort.SliceStable(entries, func(i, j int) bool {
			a, b := entries[i], entries[j]
			if a.depth != b.depth {
				return a.depth < b.depth
			}
			return a.row.DesiredPath < b.row.DesiredPath
		})
	}
	return index
}

func (s *Store) SyncPlacements(ctx context.Context, query SyncPlacementQuery) (SyncPlacementResult, error) {
	if query.Page < 0 || len(query.Search) > 1024 || len(query.EntityIDs) > gitPlanTargetLimit {
		return SyncPlacementResult{}, domain.Fail("INVALID_ARGUMENT", "Use a positive page, a search of up to 1024 bytes, and up to 128 requested entities.")
	}
	view, err := s.Load(ctx)
	if err != nil {
		return SyncPlacementResult{}, err
	}
	gitlab, err := s.placementGitLabOrigins(view)
	if err != nil {
		return SyncPlacementResult{}, err
	}
	var policy placementPolicy
	if !query.IncludeExcluded {
		policy, err = s.policy(view)
		if err != nil {
			return SyncPlacementResult{}, err
		}
	}
	return s.syncPlacements.describe(view, gitlab, policy).page(ctx, query, placementIdentityVerified)
}

func (index *syncPlacementIndex) page(ctx context.Context, query SyncPlacementQuery, verify func(*os.Root, *domain.Binding) bool) (SyncPlacementResult, error) {
	result := SyncPlacementResult{Summary: index.summary, Requested: []SyncPlacementRow{}}
	for _, id := range query.EntityIDs {
		entry, exists := index.byID[id]
		if exists && (query.FilterWorkspaceID == "" || entry.row.WorkspaceID == query.FilterWorkspaceID) {
			result.Requested = append(result.Requested, entry.row)
		}
	}
	if query.SummaryOnly {
		return result, nil
	}
	entries := index.pending
	if query.Recorded {
		entries = index.recorded
	}
	search := strings.ToLower(strings.TrimSpace(strings.ReplaceAll(query.Search, "\\", "/")))
	requestedPage := max(1, query.Page)
	selected := make([]indexedSyncPlacement, 0, syncPlacementPageSize)
	last := make([]indexedSyncPlacement, 0, syncPlacementPageSize)
	total := 0
	for _, entry := range entries {
		if (query.FilterWorkspaceID == "" || entry.row.WorkspaceID == query.FilterWorkspaceID) &&
			(query.Kind == "" || entry.row.Action == query.Kind) && strings.Contains(entry.search, search) {
			if total%syncPlacementPageSize == 0 {
				last = last[:0]
			}
			if total/syncPlacementPageSize+1 == requestedPage {
				selected = append(selected, entry)
			}
			last = append(last, entry)
			total++
		}
	}
	count := max(1, (total+syncPlacementPageSize-1)/syncPlacementPageSize)
	page := min(requestedPage, count)
	if requestedPage > count {
		selected = last
	}
	result.Page = &SyncPlacementPage{Page: page, PageCount: count, PageSize: syncPlacementPageSize, Total: total, Rows: make([]SyncPlacementRow, 0, len(selected))}
	roots := make(map[string]*os.Root)
	defer func() {
		for _, root := range roots {
			if root != nil {
				_ = root.Close()
			}
		}
	}()
	for _, entry := range selected {
		if ctx.Err() != nil {
			return SyncPlacementResult{}, domain.Fail("CANCELLED", "The placement query was cancelled.")
		}
		row := entry.row
		if query.Recorded {
			root, loaded := roots[row.WorkspaceID]
			if !loaded {
				root, _ = os.OpenRoot(index.roots[row.WorkspaceID])
				roots[row.WorkspaceID] = root
			}
			if verify(root, entry.binding) {
				row.State = "verified"
			} else {
				row.State = "needs-verification"
			}
		}
		result.Page.Rows = append(result.Page.Rows, row)
	}
	return result, nil
}
