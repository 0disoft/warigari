package storage

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"warigari/internal/domain"
)

func TestRestorePlacementResolutionSavesAnApplicablePlan(t *testing.T) {
	ctx := context.Background()
	s, root, workspace := registeredFixture(t)
	id := addCategory(t, s, workspace, "Group", nil)
	original := filepath.Join(root, "Group")
	if err := os.WriteFile(filepath.Join(original, "quarantined"), []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	receipt, err := s.Execute(ctx, change("category.remove", workspace, map[string]any{"categoryId": id, "removalPolicy": "quarantine"}))
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(original, 0700); err != nil {
		t.Fatal(err)
	}
	blocked, err := s.Prepare(ctx, change("trash.restore", workspace, map[string]any{"operationId": receipt.OperationID, "entityId": id}), true)
	if err != nil || blocked.Plan.State != "blocked" || len(blocked.Plan.Conflicts) != 1 {
		t.Fatalf("expected an occupied destination conflict: %s, %v", blocked.Plan.State, err)
	}
	conflict := blocked.Plan.Conflicts[0].(map[string]any)["id"]

	// Preserve a blocked plan saved by the old resolver, which stored the wrong argument.
	legacy := domain.Clone(blocked)
	legacy.Plan.ID = domain.ID("plan")
	legacy.Arguments["relativePath"] = "Ignored"
	raw, err := domain.Encode(legacy)
	if err != nil {
		t.Fatal(err)
	}
	journal := filepath.Join(s.Directory, "plans", legacy.Plan.ID+".json")
	if err = os.WriteFile(journal, raw, 0600); err != nil {
		t.Fatal(err)
	}
	_, err = s.Resolve(ctx, legacy.Plan.ID, domain.ID("req"), domain.Hash("missing path"),
		[]map[string]any{{"conflictId": conflict, "choice": "choose-placement", "name": "Ignored"}}, true)
	requireCode(t, err, "INVALID_ARGUMENT")
	resolved, err := s.Resolve(ctx, legacy.Plan.ID, domain.ID("req"), domain.Hash("new path"),
		[]map[string]any{{"conflictId": conflict, "choice": "choose-placement", "relativePath": "Alternate"}}, true)
	if err != nil || resolved.Plan.State != "ready" || resolved.Arguments["destination"] != "Alternate" {
		t.Fatalf("expected an applicable alternate restore: %s, %v", resolved.Plan.State, err)
	}
	if _, err = s.Apply(ctx, resolved.Plan.ID, domain.ID("req"), domain.Hash("apply restore")); err != nil {
		t.Fatal(err)
	}
	if restored, err := os.ReadFile(filepath.Join(root, "Alternate", "quarantined")); err != nil || string(restored) != "original" {
		t.Fatalf("original content was not restored: %v", err)
	}
	if entries, err := os.ReadDir(original); err != nil || len(entries) != 0 {
		t.Fatalf("the occupied destination changed: %v", err)
	}
	if preserved, err := os.ReadFile(journal); err != nil || string(preserved) != string(raw) {
		t.Fatalf("legacy plan evidence changed: %v", err)
	}
}
