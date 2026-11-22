package storage

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"warigari/internal/domain"
)

func TestSyncResolutionPersistsIndependentDecisionsAcrossAttempts(t *testing.T) {
	ctx := context.Background()
	remote := syncRemotes(t)
	a, aroot := syncDevice(t, remote)
	b, broot := syncDevice(t, remote)
	created, err := a.Execute(ctx, change("workspace.create", "", map[string]any{"name": "Default", "root": aroot}))
	if err != nil {
		t.Fatal(err)
	}
	workspace := created.WorkspaceID
	first := addCategory(t, a, workspace, "First", nil)
	second := addCategory(t, a, workspace, "Second", nil)
	connectSync(t, a)
	syncChange(t, a, "sync.upload", map[string]any{})
	connectSync(t, b)
	syncChange(t, b, "sync.download", map[string]any{})
	if _, err := b.Execute(ctx, change("workspace.attach", workspace, map[string]any{"root": broot})); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{first, second} {
		if _, err := b.Execute(ctx, change("category.place", workspace, map[string]any{"categoryId": id})); err != nil {
			t.Fatal(err)
		}
	}
	rename := func(store *Store, id, name string) {
		t.Helper()
		if _, err := store.Execute(ctx, change("category.rename", workspace, map[string]any{"categoryId": id, "name": name})); err != nil {
			t.Fatal(err)
		}
	}
	rename(a, first, "Remote First")
	rename(a, second, "Remote Second")
	rename(b, first, "Local First")
	rename(b, second, "Local Second")
	localFile := filepath.Join(broot, "Local First", "keep.txt")
	if err := os.WriteFile(localFile, []byte("local contents"), 0600); err != nil {
		t.Fatal(err)
	}
	syncChange(t, a, "sync.upload", map[string]any{})
	blocked, err := b.SyncPrepare(ctx, change("sync.download", "", map[string]any{}), true)
	if err != nil || blocked.State != "blocked" || len(blocked.Conflicts) != 2 {
		t.Fatalf("expected two unresolved renames: %s, %+v, %v", blocked.State, blocked.Conflicts, err)
	}
	conflicts := map[string]string{}
	for _, conflict := range blocked.Conflicts {
		if conflict.Field != "name" {
			t.Fatalf("unexpected conflict: %+v", conflict)
		}
		conflicts[conflict.EntityID] = conflict.ID
	}
	if conflicts[first] == "" || conflicts[second] == "" {
		t.Fatalf("conflict IDs are not attached to the two renamed categories: %+v", conflicts)
	}
	before, err := b.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	plans, err := b.SyncPlans(ctx)
	if err != nil {
		t.Fatal(err)
	}

	firstChoice := map[string]any{"conflictId": conflicts[first], "choice": "use-remote"}
	wrongChoice := map[string]any{"conflictId": domain.StableID("conflict", "unrelated"), "choice": "keep-local"}
	_, err = b.SyncResolve(ctx, blocked.ID, domain.ID("req"), domain.Hash("invalid combination"), []map[string]any{firstChoice, wrongChoice}, true)
	requireCode(t, err, "INVALID_ARGUMENT")
	remainingPlans, err := b.SyncPlans(ctx)
	if err != nil || len(remainingPlans) != len(plans) {
		t.Fatalf("rejecting mixed valid and invalid choices left a plan behind: %d, %v", len(remainingPlans), err)
	}
	original, err := b.SyncPlan(ctx, blocked.ID)
	if err != nil || original == nil || original.State != "blocked" || len(original.Decisions) != 0 || len(original.Conflicts) != 2 {
		t.Fatalf("invalid choices changed the original blocked plan: %+v, %v", original, err)
	}

	partial, err := b.SyncResolve(ctx, blocked.ID, domain.ID("req"), domain.Hash("first resolution"), []map[string]any{firstChoice}, true)
	if err != nil || partial.State != "blocked" || len(partial.Conflicts) != 1 || partial.Conflicts[0].ID != conflicts[second] {
		t.Fatalf("resolving one conflict must leave the other blocked: %s, %+v, %v", partial.State, partial.Conflicts, err)
	}
	_, err = b.SyncApply(ctx, partial, domain.ID("req"), domain.Hash("incomplete apply"))
	requireCode(t, err, "PLAN_BLOCKED")
	stillPending, err := b.Load(ctx)
	if err != nil || domain.Hash(stillPending.Snapshot) != domain.Hash(before.Snapshot) {
		t.Fatalf("an incomplete resolution changed accepted metadata: %v", err)
	}

	reopened, err := New(b.Directory, b.Validator)
	if err != nil {
		t.Fatal(err)
	}
	reopened.Git = b.Git
	secondChoice := map[string]any{"conflictId": conflicts[second], "choice": "keep-local"}
	resolved, err := reopened.SyncResolve(ctx, partial.ID, domain.ID("req"), domain.Hash("second resolution"), []map[string]any{secondChoice}, true)
	if err != nil || resolved.State != "ready" || len(resolved.Conflicts) != 0 {
		t.Fatalf("the final choice did not combine with the saved first choice: %s, %+v, %v", resolved.State, resolved.Conflicts, err)
	}
	op, err := reopened.SyncApply(ctx, resolved, domain.ID("req"), domain.Hash("apply both resolutions"))
	if err != nil || op.State != "succeeded" || !op.Accepted {
		t.Fatalf("the mixed local and remote decisions were not accepted: %s, %v", op.State, err)
	}
	after, err := reopened.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	current, _ := after.Snapshot.Find(workspace)
	names := map[string]string{}
	for _, category := range current.Categories {
		names[category.ID] = category.Name
	}
	if len(names) != 2 || names[first] != "Remote First" || names[second] != "Local Second" {
		t.Fatalf("download did not preserve each explicit choice and category identity: %+v", names)
	}
	baseline := after.Snapshot.SyncBase
	if baseline == nil || domain.Hash(*baseline) != domain.Hash(resolved.Remote) {
		t.Fatal("the download treated local-only choices as already published to the remote")
	}
	if raw, err := os.ReadFile(localFile); err != nil || string(raw) != "local contents" {
		t.Fatalf("catalog-only resolution did not preserve local workspace files: %q, %v", raw, err)
	}
	if _, err := os.Stat(filepath.Join(broot, "Remote First")); !os.IsNotExist(err) {
		t.Fatalf("catalog resolution should not place the remote folder name on disk: %v", err)
	}
}
