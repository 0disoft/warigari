package storage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"warigari/internal/domain"
)

func TestLegacyReceiptHistoryMovesOutsideSnapshotLimits(t *testing.T) {
	ctx := context.Background()
	s, root, workspace := registeredFixture(t)
	const legacyCount = 12_400
	legacy := make([]domain.Receipt, legacyCount+200)
	if err := s.locked(ctx, true, func(store *os.Root) error {
		view, err := s.loadBase(store, true)
		if err != nil {
			return err
		}
		catalogRevision := view.Snapshot.CatalogRevision()
		for i := range legacy {
			legacy[i] = domain.Receipt{
				PlanID:          fmt.Sprintf("plan_00000000-0000-4000-8000-%012x", i+1),
				RequestID:       fmt.Sprintf("req_00000000-0000-4000-8000-%012x", i+1),
				RequestDigest:   domain.Hash(i),
				Command:         "workspace.select",
				WorkspaceID:     workspace,
				CatalogRevision: catalogRevision,
				LocalRevision:   view.Snapshot.Local.Revision,
			}
		}
		target := snapshotForPlan(view.Snapshot)
		target.Receipts = legacy
		raw, err := domain.Encode(target)
		if err != nil {
			return err
		}
		if _, err := domain.Parse(raw); err == nil {
			t.Fatal("fixture does not exceed the old inline JSON limit")
		}
		target.Receipts = legacy[:legacyCount]
		return s.commit(store, view, target)
	}); err != nil {
		t.Fatal(err)
	}
	// A file operation also persists plans and checkpoints. A large legacy
	// ledger must not leak into those documents before the migration commits.
	addCategory(t, s, workspace, "After migration", nil)
	if _, err := os.Stat(filepath.Join(root, "After migration")); err != nil {
		t.Fatal(err)
	}
	if err := s.locked(ctx, true, func(store *os.Root) error {
		view, err := s.loadBase(store, true)
		if err != nil {
			return err
		}
		target := domain.Clone(view.Snapshot)
		entries := make(map[string]domain.Receipt)
		for _, record := range legacy[legacyCount:] {
			rememberReceipt(entries, record)
		}
		if err := s.saveReceiptEntries(store, &target, entries); err != nil {
			return err
		}
		return s.commit(store, view, target)
	}); err != nil {
		t.Fatal(err)
	}
	reopened, err := New(s.Directory, s.Validator)
	if err != nil {
		t.Fatal(err)
	}
	before, err := reopened.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if before.Snapshot.ReceiptIndex == "" || len(before.Snapshot.Receipts) != 0 {
		t.Fatal("the current snapshot still contains the execution history")
	}
	stat, err := os.Stat(filepath.Join(s.Directory, "state.json"))
	if err != nil || stat.Size() >= 16<<10 {
		t.Fatalf("the compact state snapshot is too large: %v, %v", stat, err)
	}
	for _, record := range []domain.Receipt{legacy[0], legacy[legacyCount-1], legacy[len(legacy)-1]} {
		request := Change{Command: record.Command, WorkspaceID: workspace, RequestID: record.RequestID, RequestDigest: record.RequestDigest}
		replayed, err := reopened.Execute(ctx, request)
		if err != nil || replayed != record {
			t.Fatalf("request lost across migration: %+v, %v", replayed, err)
		}
		request.RequestDigest = domain.Hash("different body")
		_, err = reopened.Execute(ctx, request)
		requireCode(t, err, "REQUEST_ID_REUSED")
	}
	if _, err := reopened.Execute(ctx, change("workspace.select", workspace, map[string]any{})); err != nil {
		t.Fatalf("writing after the old snapshot limit failed: %v", err)
	}
}

func TestReceiptIndexFollowsSnapshotPublicationAndRecovery(t *testing.T) {
	ctx := context.Background()
	s, _, workspace := registeredFixture(t)
	before, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	request := change("workspace.select", workspace, map[string]any{})
	for _, fault := range []string{"before-intent", "after-intent"} {
		s.Fault = func(stage string) error {
			if stage == fault {
				return errors.New("interrupted publication")
			}
			return nil
		}
		if _, err := s.Execute(ctx, request); err == nil {
			t.Fatal("the publication fault was not reached: " + fault)
		}
		s.Fault = nil
		if fault == "before-intent" {
			view, err := s.Load(ctx)
			if err != nil || *view.Digest != *before.Digest {
				t.Fatalf("an unpublished index changed the current snapshot: %v", err)
			}
			if err := s.locked(ctx, false, func(root *os.Root) error {
				record, err := s.findReceipt(root, view.Snapshot, request.RequestID)
				if record != nil {
					t.Fatal("an unpublished receipt was visible to a replay")
				}
				return err
			}); err != nil {
				t.Fatal(err)
			}
		}
	}
	reopened, err := New(s.Directory, s.Validator)
	if err != nil {
		t.Fatal(err)
	}
	first, err := reopened.Execute(ctx, request)
	if err != nil || first.RequestID != request.RequestID {
		t.Fatalf("WAL recovery lost the execution receipt: %+v, %v", first, err)
	}
	aliasID, aliasDigest := domain.ID("req"), domain.Hash("replay plan")
	alias, err := reopened.Apply(ctx, first.PlanID, aliasID, aliasDigest)
	if err != nil || alias.RequestID != aliasID || alias.PlanID != first.PlanID {
		t.Fatalf("plan replay lost the original result: %+v, %v", alias, err)
	}
	after, err := reopened.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	backup := filepath.Base(snapshotName(*before.Digest))
	if _, err := reopened.Restore(ctx, backup, after.Digest, true); err != nil {
		t.Fatal(err)
	}
	_, err = reopened.Execute(ctx, request)
	requireCode(t, err, "USER_SELECTION_REQUIRED")
	aliasRequest := request
	aliasRequest.RequestID, aliasRequest.RequestDigest = aliasID, aliasDigest
	_, err = reopened.Execute(ctx, aliasRequest)
	requireCode(t, err, "USER_SELECTION_REQUIRED")
}

func TestDamagedReceiptIndexBlocksExecutionWithoutReplacingState(t *testing.T) {
	ctx := context.Background()
	s, _, workspace := registeredFixture(t)
	view, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	node := filepath.Join(s.Directory, receiptNodeName(view.Snapshot.ReceiptIndex))
	if err := os.WriteFile(node, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = s.Execute(ctx, change("workspace.select", workspace, map[string]any{}))
	requireCode(t, err, "IO_FAILED")
	raw, err := os.ReadFile(filepath.Join(s.Directory, "state.json"))
	if err != nil || domain.Digest(raw) != *view.Digest {
		t.Fatalf("damaged receipt metadata changed the snapshot: %v", err)
	}
}
