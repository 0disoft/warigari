package storage

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"warigari/internal/domain"
)

func TestSyncHistoryRevalidatesChangedJournalContents(t *testing.T) {
	ctx := context.Background()
	fixture := syncRemotes(t)
	s, _ := syncDevice(t, fixture)
	connectSync(t, s)
	history, err := s.SyncOperations(ctx, "", "list")
	if err != nil || len(history) != 1 || history[0].State != "succeeded" {
		t.Fatalf("expected one completed operation: %v", err)
	}
	op := history[0]
	again, err := s.SyncOperations(ctx, "", "list")
	if err != nil || len(again) != 1 || domain.Hash(again[0]) != domain.Hash(op) {
		t.Fatalf("reused validation changed history: %v", err)
	}
	op.Plan.Target.Workspaces = append(op.Plan.Target.Workspaces, domain.Workspace{
		ID: domain.ID("ws"), Name: "Different",
		Scan:       domain.Scan{Disabled: []string{}, Patterns: []string{}},
		Categories: []domain.Category{}, Repositories: []domain.Repository{},
	})
	raw, err := domain.Encode(op)
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(s.Directory, "sync-operations", op.ID+".json")
	if err = os.WriteFile(name, raw, 0600); err != nil {
		t.Fatal(err)
	}
	_, err = s.SyncOperations(ctx, "", "list")
	requireCode(t, err, "SCHEMA_INVALID")
	if persisted, err := os.ReadFile(name); err != nil || string(persisted) != string(raw) {
		t.Fatalf("invalid journal was rewritten: %v", err)
	}
}
