package storage

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"warigari/internal/domain"
)

func TestSyncPlacementPageBoundsFilesystemChecks(t *testing.T) {
	for _, size := range []int{100, 500, 1000} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			workspace := domain.Workspace{ID: "workspace", Name: "Workspace"}
			local := domain.LocalWorkspace{WorkspaceID: workspace.ID, Root: t.TempDir()}
			identity, revision := "recorded", "applied"
			for i := range size {
				id, name := fmt.Sprintf("category-%04d", i), fmt.Sprintf("folder-%04d", i)
				workspace.Categories = append(workspace.Categories, domain.Category{ID: id, Name: name})
				if i%2 == 0 {
					local.Bindings = append(local.Bindings, domain.Binding{EntityID: id, ActualPath: name, AppliedRevision: &revision, DirectoryIdentity: &identity})
				}
			}
			index := indexSyncPlacements(domain.Snapshot{
				Catalog: domain.Catalog{Workspaces: []domain.Workspace{workspace}},
				Local:   domain.LocalState{Workspaces: []domain.LocalWorkspace{local}},
			}, nil)
			checks := 0
			verify := func(root *os.Root, binding *domain.Binding) bool {
				if root == nil || binding == nil {
					t.Fatal("recorded placement was checked without its root or binding")
				}
				checks++
				return true
			}
			metadata, err := index.page(t.Context(), SyncPlacementQuery{SummaryOnly: true, EntityIDs: []string{"category-0000", "category-0001"}}, verify)
			if err != nil || metadata.Page != nil || checks != 0 || metadata.Summary.Pending != size/2 ||
				metadata.Summary.Recorded != size/2 || len(metadata.Requested) != 2 || metadata.Requested[0].State != "recorded" {
				t.Fatalf("unexpected summary: %+v, checks=%d, err=%v", metadata, checks, err)
			}
			page, err := index.page(t.Context(), SyncPlacementQuery{Page: 2}, verify)
			if err != nil || len(page.Page.Rows) != 20 || checks != 0 || page.Page.Rows[0].EntityID != "category-0041" {
				t.Fatalf("unexpected pending page: %+v, checks=%d, err=%v", page.Page, checks, err)
			}
			recorded, err := index.page(t.Context(), SyncPlacementQuery{Page: 2, Recorded: true}, verify)
			if err != nil || len(recorded.Page.Rows) != 20 || checks != 20 || recorded.Page.Rows[0].State != "verified" {
				t.Fatalf("unexpected recorded page: %+v, checks=%d, err=%v", recorded.Page, checks, err)
			}
			filtered, err := index.page(t.Context(), SyncPlacementQuery{Page: 100, Search: "FOLDER-0001", Kind: "category.place"}, verify)
			if err != nil || filtered.Page.Page != 1 || filtered.Page.Total != 1 || filtered.Page.Rows[0].EntityID != "category-0001" {
				t.Fatalf("unexpected filtered page: %+v, err=%v", filtered.Page, err)
			}
			legacyRows := make([]map[string]any, 0, len(index.pending))
			for _, entry := range index.pending {
				row := entry.row
				legacyRows = append(legacyRows, map[string]any{"workspaceId": row.WorkspaceID, "entityId": row.EntityID, "kind": row.Kind, "desiredPath": row.DesiredPath, "hasBinding": false})
			}
			legacy, _ := json.Marshal(legacyRows)
			payload, _ := json.Marshal(page)
			// Compare a complete legacy row list to the new page and its summary.
			if len(payload) >= len(legacy) {
				t.Fatalf("bounded response was not smaller: %d >= %d", len(payload), len(legacy))
			}
			t.Logf("legacy rows: %d bytes; page and summary: %d bytes; live checks: pending=0, recorded=20", len(legacy), len(payload))
		})
	}
}

func TestSyncPlacementRecordedPageRechecksReplacedDirectory(t *testing.T) {
	store, root, workspace := registeredFixture(t)
	category := addCategory(t, store, workspace, "Folder", nil)
	query := SyncPlacementQuery{Recorded: true}
	before, err := store.SyncPlacements(t.Context(), query)
	if err != nil || before.Summary.Pending != 0 || before.Summary.Recorded != 1 ||
		len(before.Page.Rows) != 1 || before.Page.Rows[0].EntityID != category || before.Page.Rows[0].State != "verified" {
		t.Fatalf("unexpected initial status: %+v, err=%v", before, err)
	}
	folder := filepath.Join(root, "Folder")
	if err := os.Rename(folder, filepath.Join(root, "Moved")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	after, err := store.SyncPlacements(t.Context(), query)
	if err != nil || after.Summary.LocalRevision != before.Summary.LocalRevision || len(after.Page.Rows) != 1 ||
		after.Page.Rows[0].State != "needs-verification" {
		t.Fatalf("stale filesystem observation: %+v, err=%v", after, err)
	}
}

func TestDeviceExclusions(t *testing.T) {
	ctx := t.Context()
	must := func(e error) {
		t.Helper()
		if e != nil {
			t.Fatal(e)
		}
	}
	a, root := fixtureStore(t)
	b, other := fixtureStore(t)
	ws, parent, sub := domain.ID("ws"), domain.ID("cat"), domain.ID("cat")
	fairy, brownie, keep := domain.ID("repo"), domain.ID("repo"), domain.ID("repo")
	w := domain.Workspace{ID: ws, Name: "Development", Scan: domain.Scan{Disabled: []string{}, Patterns: []string{}},
		Categories:   []domain.Category{{ID: parent, Name: "Shared"}, {ID: sub, Name: "Systems", ParentID: &parent}},
		Repositories: []domain.Repository{{ID: fairy, CategoryID: &sub, DirectoryName: "fairyc"}, {ID: brownie, CategoryID: &sub, DirectoryName: "browniec"}, {ID: keep, CategoryID: &parent, DirectoryName: "tools"}}}
	publish := func(s *Store, dir string) {
		must(s.locked(ctx, true, func(data *os.Root) error {
			v, e := s.loadBase(data, false)
			if e != nil {
				return e
			}
			snap := v.Snapshot
			if !v.Initialized {
				device, e := s.Seed(data, true)
				if e != nil {
					return e
				}
				snap = domain.Empty(device)
				snap.Local.ActiveID = &ws
				snap.Local.Workspaces = []domain.LocalWorkspace{{WorkspaceID: ws, Root: dir, Bindings: []domain.Binding{}, Diagnostics: []domain.Diagnostic{}}}
			}
			snap.Catalog.Workspaces = []domain.Workspace{w}
			return s.commit(data, v, snap)
		}))
	}
	publish(a, root)
	publish(b, other)
	page := func(s *Store, n int, all bool) SyncPlacementResult {
		t.Helper()
		p, e := s.SyncPlacements(ctx, SyncPlacementQuery{IncludeExcluded: all})
		must(e)
		if p.Summary.Pending != n || p.Page.Total != n {
			t.Fatalf("pending %d: %+v", n, p)
		}
		return p
	}
	before := page(a, 5, false)
	none := ""
	saved, e := a.RestoreProjects(ctx, ws, &none, []string{fairy, keep})
	must(e)
	plan, e := a.Prepare(ctx, change("category.place", ws, map[string]any{"categoryId": parent}), true)
	must(e)
	policy, e := a.Exclusions(ctx)
	must(e)
	set := func(id string, excluded bool) {
		t.Helper()
		policy, e = a.SetExclusion(ctx, ws, id, policy.Revision, excluded)
		must(e)
	}
	set(fairy, true)
	page(a, 4, false)
	_, e = a.SetExclusion(ctx, ws, brownie, "initial", true)
	requireCode(t, e, "PLAN_STALE")
	set(brownie, true)
	after := page(a, 2, false)
	remote := page(b, 5, false)
	page(a, 5, true)
	if after.Summary.CatalogRevision != remote.Summary.CatalogRevision || after.Summary.CatalogRevision != before.Summary.CatalogRevision || after.Summary.LocalRevision != before.Summary.LocalRevision {
		t.Fatal("device choice leaked into snapshot")
	}
	if after.Page.Rows[0].EntityID != parent || after.Page.Rows[1].EntityID != keep {
		t.Fatal(after.Page.Rows)
	}
	_, e = a.Apply(ctx, plan.Plan.ID, domain.ID("req"), domain.Hash("apply"))
	requireCode(t, e, "PLAN_STALE")
	_, e = a.NextRestoreActions(ctx, ws, saved.Revision, nil)
	requireCode(t, e, "PLAN_STALE")
	selected, e := a.RestoreProjects(ctx, ws, nil, nil)
	must(e)
	if len(selected.Entries) != 1 || selected.Entries[0].ID != keep {
		t.Fatal(selected)
	}
	_, e = a.NextRestoreActions(ctx, ws, "", []string{fairy})
	requireCode(t, e, "PLAN_BLOCKED")
	health, e := a.WorkspaceHealthReport(ctx, ws, nil, nil, false, EnvironmentTools{})
	must(e)
	if health.Total != 1 {
		t.Fatal(health)
	}
	inventory, e := a.RestoreInventory(ctx, ws, "", 1, false, nil)
	must(e)
	if inventory.Total != 1 {
		t.Fatal(inventory)
	}
	update, e := a.PrepareWorkspaceUpdate(ctx, ws, false)
	must(e)
	if len(update.Projects) != 1 || update.Projects[0].ID != keep {
		t.Fatal(update)
	}
	w.Repositories[0].DirectoryName = "renamed"
	publish(a, root)
	page(a, 2, false)
	w.Repositories[0].ID = domain.ID("repo")
	publish(a, root)
	page(a, 4, false)
	set(brownie, false)
	page(a, 5, false)
	if entries, e := os.ReadDir(root); e != nil || len(entries) != 0 {
		t.Fatal("checkout created", entries, e)
	}
}

func TestDevicePolicyInvalidatesUpdateEvenAfterUndo(t *testing.T) {
	s, root, ws, linked := gitWorkspace(t)
	ctx := t.Context()
	_, err := s.SetExclusion(ctx, ws, linked, "initial", true)
	requireCode(t, err, "PLAN_BLOCKED")
	id := domain.ID("repo")
	err = s.locked(ctx, true, func(data *os.Root) error {
		view, err := s.loadBase(data, false)
		if err != nil {
			return err
		}
		snap := domain.Clone(view.Snapshot)
		w, _ := snap.Find(ws)
		w.Repositories = append(w.Repositories, domain.Repository{ID: id, DirectoryName: "unlinked"})
		return s.commit(data, view, snap)
	})
	if err != nil {
		t.Fatal(err)
	}
	set := func(revision string, exclude bool) string {
		result, err := s.SetExclusion(ctx, ws, id, revision, exclude)
		if err != nil {
			t.Fatal(err)
		}
		return result.Revision
	}
	token := set("initial", true)
	dir := filepath.Join(root, "project")
	initial := gitFixture(t, dir, "rev-parse", "HEAD")
	author := filepath.Join(t.TempDir(), "author")
	gitFixture(t, root, "clone", gitFixture(t, dir, "remote", "get-url", "origin"), author)
	gitFixture(t, author, "-c", "user.name=Fixture", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-m", "next")
	gitFixture(t, author, "push", "origin", "main")
	plan, err := s.PrepareWorkspaceUpdate(ctx, ws, true)
	if err != nil || len(plan.Projects) != 1 || plan.Projects[0].State != "ready" {
		t.Fatal(plan, err)
	}
	token = set(set(token, false), true)
	_, err = s.WorkspaceUpdateResult(ctx, ws, plan.ID, true)
	requireCode(t, err, "PLAN_STALE")
	if gitFixture(t, dir, "rev-parse", "HEAD") != initial {
		t.Fatal("stale approval moved HEAD")
	}
	policyPath := filepath.Join(s.Directory, policyFile)
	raw, err := os.ReadFile(policyPath)
	if err != nil {
		t.Fatal(err)
	}
	var policy placementPolicy
	if err = json.Unmarshal(raw, &policy); err != nil {
		t.Fatal(err)
	}
	policy.Version++
	future, err := json.Marshal(policy)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(policyPath, future, 0600); err != nil {
		t.Fatal(err)
	}
	_, err = s.SetExclusion(ctx, ws, id, token, false)
	requireCode(t, err, "SCHEMA_UNSUPPORTED")
	preserved, err := os.ReadFile(policyPath)
	if err != nil || string(preserved) != string(future) {
		t.Fatal("unsupported policy overwritten")
	}
}
