package storage

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"warigari/internal/domain"
)

func TestSavedRestoreSelectionIsLocalAndReportsCatalogAndPathChanges(t *testing.T) {
	validator, err := domain.DefaultValidator()
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	store, err := New(filepath.Join(home, "metadata"), validator)
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(home, "checkout")
	if err := os.MkdirAll(filepath.Join(root, "occupied"), 0700); err != nil {
		t.Fatal(err)
	}
	workspaceID := domain.ID("ws")
	makeRepo := func(name string) domain.Repository {
		return domain.Repository{ID: domain.ID("repo"), DirectoryName: name,
			GitHub: &domain.GitHub{Host: "github.com", Owner: "fixture", Name: name}}
	}
	repository, removed, occupied := makeRepo("original"), makeRepo("removed"), makeRepo("occupied")
	initial := domain.Workspace{ID: workspaceID, Name: "Fixture",
		Scan: domain.Scan{Disabled: []string{}, Patterns: []string{}}, Categories: []domain.Category{},
		Repositories: []domain.Repository{repository, removed, occupied}}
	publish := func(workspace domain.Workspace) {
		t.Helper()
		err := store.locked(t.Context(), true, func(data *os.Root) error {
			view, err := store.loadBase(data, false)
			if err != nil {
				return err
			}
			snapshot := view.Snapshot
			if !view.Initialized {
				device, err := store.Seed(data, true)
				if err != nil {
					return err
				}
				snapshot = domain.Empty(device)
				snapshot.Local.ActiveID = &workspaceID
				snapshot.Local.Workspaces = append(snapshot.Local.Workspaces, domain.LocalWorkspace{
					WorkspaceID: workspaceID, Root: root, Bindings: []domain.Binding{}, Diagnostics: []domain.Diagnostic{},
				})
			}
			snapshot.Catalog.Workspaces = []domain.Workspace{workspace}
			return store.commit(data, view, snapshot)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	publish(initial)
	empty, err := store.RestoreProjects(t.Context(), workspaceID, nil, nil)
	if err != nil || empty.Revision != "" || len(empty.Entries) != 0 {
		t.Fatalf("initial selection: %+v, %v", empty, err)
	}
	before, err := store.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	selection, err := store.RestoreProjects(t.Context(), workspaceID, &empty.Revision, []string{repository.ID, removed.ID, occupied.ID})
	if err != nil || len(selection.Entries) != 3 || selection.Revision == "" {
		t.Fatalf("saved selection: %+v, %v", selection, err)
	}
	after, err := store.Load(t.Context())
	if err != nil || *before.Digest != *after.Digest {
		t.Fatal("saving the selection changed the catalog snapshot")
	}
	reopened, err := New(store.Directory, validator)
	if err != nil {
		t.Fatal(err)
	}
	moved := repository
	moved.DirectoryName = "renamed"
	changed := initial
	changed.Repositories = []domain.Repository{moved, occupied}
	publish(changed)
	next, err := reopened.RestoreProjects(t.Context(), workspaceID, nil, nil)
	if err != nil || next.Revision != selection.Revision {
		t.Fatalf("reopened selection: %+v, %v", next, err)
	}
	index := map[string]RestoreSelectionEntry{}
	for _, entry := range next.Entries {
		index[entry.ID] = entry
	}
	if row := index[repository.ID]; row.State != "pending" || !row.Moved || row.PreviousPath != "original" || row.DesiredPath != "renamed" {
		t.Fatalf("the moved repository was not retained by ID: %+v", row)
	}
	if row := index[removed.ID]; row.State != "missing" || row.PreviousPath != "removed" {
		t.Fatalf("the removed repository was not retained for review: %+v", row)
	}
	if row := index[occupied.ID]; row.State != "conflict" {
		t.Fatalf("the occupied local path was not reported: %+v", row)
	}
	metadata, err := reopened.RestoreProjectMetadata(t.Context(), workspaceID, nil, nil)
	if err != nil || metadata.Revision != next.Revision {
		t.Fatalf("metadata-only selection: %+v, %v", metadata, err)
	}
	for _, entry := range metadata.Entries {
		expected := "unconfirmed"
		if entry.ID == removed.ID {
			expected = "missing"
		}
		if entry.State != expected || entry.DesiredPath != index[entry.ID].DesiredPath || entry.Moved != index[entry.ID].Moved {
			t.Fatalf("metadata-only row: %+v", entry)
		}
	}
	_, err = reopened.RestoreProjects(t.Context(), workspaceID, &empty.Revision, []string{occupied.ID})
	var fault *domain.Fault
	if !errors.As(err, &fault) || fault.Code != "PLAN_STALE" {
		t.Fatalf("a stale selection overwrote the saved one: %v", err)
	}
	other, err := New(filepath.Join(home, "other-device"), validator)
	if err != nil {
		t.Fatal(err)
	}
	payload, _ := domain.ExportWorkspace(changed, "")
	raw, _ := domain.Encode(payload)
	review, err := other.ImportWorkspace(t.Context(), raw, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.ImportWorkspace(t.Context(), raw, review.Review); err != nil {
		t.Fatal(err)
	}
	unshared, err := other.RestoreProjects(t.Context(), workspaceID, nil, nil)
	if err != nil || len(unshared.Entries) != 0 {
		t.Fatalf("the selection reached another device: %+v, %v", unshared, err)
	}
}
