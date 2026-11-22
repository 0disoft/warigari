package storage

import (
	"context"
	"errors"
	"testing"
	"warigari/internal/domain"
)

func TestSyncLocalAcceptanceRemainsRecoverableAfterSnapshotWriteFailure(t *testing.T) {
	ctx := context.Background()
	for _, point := range []string{"before-intent", "after-intent", "after-publish"} {
		t.Run(point, func(t *testing.T) {
			fixture := syncRemotes(t)
			source, root := syncDevice(t, fixture)
			workspace, _, _ := sourceCatalog(t, source, root, fixture)
			connectSync(t, source)
			syncChange(t, source, "sync.upload", map[string]any{})
			destination, _ := syncDevice(t, fixture)
			connectSync(t, destination)
			plan, err := destination.SyncPrepare(ctx, change("sync.download", "", map[string]any{}), true)
			if err != nil {
				t.Fatal(err)
			}
			destination.Fault = func(at string) error {
				if at == point {
					return errors.New("snapshot write was interrupted")
				}
				return nil
			}
			op, err := destination.SyncApply(ctx, plan, domain.ID("req"), domain.Hash(point))
			want := "interrupted"
			if point == "before-intent" {
				want = "failed"
			}
			if err != nil || op.State != want || op.Accepted {
				t.Fatalf("apply state=%q accepted=%t err=%v, want %q", op.State, op.Accepted, err, want)
			}
			if want == "failed" {
				return
			}

			destination.Fault = nil
			destination.Git.Run = func(context.Context, string, string, ...string) ([]byte, error) {
				t.Fatal("recovering an accepted download attempted transport")
				return nil, nil
			}
			ops, err := destination.SyncOperations(ctx, op.ID, "resume")
			if err != nil || len(ops) != 1 || ops[0].State != "succeeded" || !ops[0].Accepted {
				t.Fatalf("could not recover the accepted snapshot: %v", err)
			}
			view, err := destination.Load(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if accepted, _ := view.Snapshot.Find(workspace); accepted == nil {
				t.Fatal("accepted catalog disappeared after recovery")
			}
		})
	}
}
