package storage

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"warigari/internal/domain"
)

func TestWorkspaceTransferOfflineAndPreservesDeviceState(t *testing.T) {
	validator, err := domain.DefaultValidator()
	if err != nil {
		t.Fatal(err)
	}
	store, err := New(filepath.Join(t.TempDir(), "metadata"), validator)
	if err != nil {
		t.Fatal(err)
	}
	parentID, chosenID := domain.ID("cat"), domain.ID("cat")
	selected := domain.Repository{ID: domain.ID("repo"), CategoryID: &chosenID, DirectoryName: "tool",
		GitHub: &domain.GitHub{Host: "github.com", Owner: "fixture", Name: "tool"}, Description: "private local note"}
	sibling := domain.Repository{ID: domain.ID("repo"), CategoryID: &parentID, DirectoryName: "sibling"}
	workspace := domain.Workspace{ID: domain.ID("ws"), Name: "Portable",
		Scan: domain.Scan{Patterns: []string{"private-ignore"}},
		Categories: []domain.Category{
			{ID: parentID, Name: "projects"},
			{ID: chosenID, Name: "selected", ParentID: &parentID},
		}, Repositories: []domain.Repository{selected, sibling}}
	doc, err := domain.ExportWorkspace(workspace, chosenID)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := domain.Encode(doc)
	if err != nil {
		t.Fatal(err)
	}
	for _, marker := range []string{"private", "sibling", "bindings", "deviceId", "localState"} {
		if bytes.Contains(raw, []byte(marker)) {
			t.Errorf("export included excluded field %q", marker)
		}
	}
	preview, err := store.ImportWorkspace(t.Context(), raw, "")
	if err != nil || !preview.Created || preview.Applied || preview.Categories != 2 || preview.Repositories != 1 || len(preview.Conflicts) != 0 {
		t.Fatalf("preview = %+v, %v", preview, err)
	}
	if _, err := os.Stat(store.Directory); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("an empty-device preview initialized storage: %v", err)
	}
	changedRaw := append(bytes.Clone(raw), '\n')
	_, err = store.ImportWorkspace(t.Context(), changedRaw, preview.Review)
	var fault *domain.Fault
	if !errors.As(err, &fault) || fault.Code != "PLAN_STALE" {
		t.Fatalf("changed file accepted without a fresh review: %v", err)
	}
	applied, err := store.ImportWorkspace(t.Context(), raw, preview.Review)
	if err != nil || !applied.Applied {
		t.Fatalf("apply = %+v, %v", applied, err)
	}
	view, err := store.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	actual, local := view.Snapshot.Find(workspace.ID)
	if actual == nil || local != nil || view.Snapshot.Local.Sync != nil || len(actual.Repositories) != 1 ||
		domain.WorkspacePaths(*actual)[selected.ID] != "projects/selected/tool" {
		t.Fatal("the import failed to preserve the layout as rootless metadata")
	}
	workspace.Repositories[0].DirectoryName = "moved"
	workspace.Repositories = append(workspace.Repositories, domain.Repository{
		ID: domain.ID("repo"), CategoryID: &chosenID, DirectoryName: "TOOL",
	})
	doc, err = domain.ExportWorkspace(workspace, "")
	if err != nil {
		t.Fatal(err)
	}
	raw, _ = domain.Encode(doc)
	conflicted, err := store.ImportWorkspace(t.Context(), raw, "")
	if err != nil || len(conflicted.Conflicts) != 2 {
		t.Fatalf("expected both identity and case-insensitive path conflicts: %+v %v", conflicted, err)
	}
	codes := map[string]bool{}
	for _, entry := range conflicted.Conflicts {
		codes[entry.Code] = true
	}
	if !codes["id"] || !codes["path"] {
		t.Fatalf("unexpected conflict codes: %+v", conflicted.Conflicts)
	}
	_, err = store.ImportWorkspace(t.Context(), raw, conflicted.Review)
	if !errors.As(err, &fault) || fault.Code != "PLAN_BLOCKED" {
		t.Fatalf("a conflicting import applied: %v", err)
	}
	current, err := store.Load(t.Context())
	if err != nil || *current.Digest != *view.Digest {
		t.Fatal("conflicted import changed local state")
	}
}
