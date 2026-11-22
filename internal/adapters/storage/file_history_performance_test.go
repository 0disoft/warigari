package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"warigari/internal/domain"
)

func TestFileHistoryRevalidatesSameSizeJournalChanges(t *testing.T) {
	ctx := context.Background()
	s, _, workspace := registeredFixture(t)
	receipt, err := s.Execute(ctx, change("category.add", workspace, map[string]any{"name": "Group", "parentId": nil}))
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(s.Directory, "operations", receipt.OperationID+".json")
	info, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Load(ctx); err != nil {
		t.Fatal(err)
	}
	history, err := s.Operate(ctx, receipt.OperationID, "show")
	if err != nil || history["operation"].(Operation).State != "succeeded" || history["completedSteps"] != 1 {
		t.Fatalf("expected one completed file action: %+v, %v", history, err)
	}
	var changed FileOperation
	if err := json.Unmarshal(original, &changed); err != nil {
		t.Fatal(err)
	}
	changed.Operation.PlanID = domain.ID("plan")
	raw, err := domain.Encode(changed)
	if err != nil || len(raw) != len(original) {
		t.Fatalf("journal fixture did not preserve byte length: %v", err)
	}
	if err := os.WriteFile(name, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(name, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	_, err = s.Load(ctx)
	requireCode(t, err, "SCHEMA_INVALID")
	if persisted, err := os.ReadFile(name); err != nil || !bytes.Equal(persisted, raw) {
		t.Fatalf("invalid journal was changed: %v", err)
	}
}
