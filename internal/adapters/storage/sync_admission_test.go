package storage

import (
	"context"
	"testing"
	"warigari/internal/domain"
)

func TestSyncApplyUnderCacheContentionLeavesNoUnownedOperation(t *testing.T) {
	ctx := context.Background()
	fixture := syncRemotes(t)
	store, _ := syncDevice(t, fixture)
	plan, err := store.SyncPrepare(ctx, change("sync.connect", "", map[string]any{
		"repository": map[string]any{"host": "github.com", "owner": "developer", "name": "catalog"},
	}), true)
	if err != nil {
		t.Fatal(err)
	}
	lease, _, err := store.syncCache(ctx)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lease.Close() })

	request, digest := domain.ID("req"), domain.Hash("apply after competing preview")
	_, err = store.SyncApply(ctx, plan, request, digest)
	requireCode(t, err, "STATE_LOCKED")
	ops, err := store.SyncOperations(ctx, "", "list")
	if err != nil || len(ops) != 0 {
		t.Fatalf("declined apply left %d operation journals: %v", len(ops), err)
	}
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}

	op, err := store.SyncApply(ctx, plan, request, digest)
	if err != nil || !op.Accepted || op.State != "succeeded" {
		t.Fatalf("retry of the declined request did not run: state=%q accepted=%t err=%v", op.State, op.Accepted, err)
	}
}
