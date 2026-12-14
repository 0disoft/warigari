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
