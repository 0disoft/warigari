package storage

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"warigari/internal/domain"
)

func fixtureStore(t testing.TB) (*Store, string) {
	t.Helper()
	v, err := domain.DefaultValidator()
	if err != nil {
		t.Fatal(err)
	}
	base := t.TempDir()
	root := filepath.Join(base, "projects")
	if err = os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	store, err := New(filepath.Join(base, "data"), v)
	if err != nil {
		t.Fatal(err)
	}
	return store, root
}
func change(command, id string, args map[string]any) Change {
	return Change{command, id, domain.ID("req"), domain.Hash(map[string]any{"command": command, "workspaceId": id, "arguments": args}), args}
}
func requireCode(t *testing.T, err error, code string) {
	t.Helper()
	var fault *domain.Fault
	if !errors.As(err, &fault) || fault.Code != code {
		t.Fatalf("expected %s; got %v", code, err)
	}
}

func TestFirstUsePreviewAndWorkspacePersistence(t *testing.T) {
	s, root := fixtureStore(t)
	ctx := context.Background()
	view, err := s.Load(ctx)
	if err != nil || view.Initialized {
		t.Fatal("fresh store is not an uninitialized read")
	}
	if _, err = os.Stat(s.Directory); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("read created the application directory")
	}
	c := change("workspace.create", "", map[string]any{"name": "Default", "root": root})
	if _, err = s.Prepare(ctx, c, false); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(s.Directory); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("dry-run created metadata")
	}
	plan, err := s.Prepare(ctx, c, true)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Plan.State != "ready" {
		t.Fatal("plan is not ready")
	}
	if _, err = s.Apply(ctx, plan.Plan.ID, domain.ID("req"), domain.Hash(plan.Plan.ID)); err != nil {
		t.Fatal(err)
	}
	view, err = s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !view.Initialized || len(view.Snapshot.Catalog.Workspaces) != 1 || view.Snapshot.Local.ActiveID == nil {
		t.Fatal("default workspace was not committed")
	}
	if len(view.Snapshot.Local.Workspaces[0].Bindings) != 0 {
		t.Fatal("unscanned folders were guessed as bindings")
	}
	entries, _ := os.ReadDir(root)
	if len(entries) != 0 {
		t.Fatal("workspace registration modified project files")
	}
	if _, err = s.Apply(ctx, plan.Plan.ID, domain.ID("req"), domain.Hash(plan.Plan.ID)); err != nil {
		t.Fatal(err)
	}
	view, _ = s.Load(ctx)
	if len(view.Snapshot.Catalog.Workspaces) != 1 {
		t.Fatal("plan replay created a duplicate")
	}
}

func TestConcurrentChangesAndRequestReplay(t *testing.T) {
	s, root := fixtureStore(t)
	ctx := context.Background()
	initial := change("workspace.create", "", map[string]any{"name": "Default", "root": root})
	r, err := s.Execute(ctx, initial)
	if err != nil {
		t.Fatal(err)
	}
	if duplicate, err := s.Execute(ctx, initial); err != nil || duplicate.WorkspaceID != r.WorkspaceID {
		t.Fatal("request replay did not return its durable outcome")
	}
	bad := initial
	bad.RequestDigest = domain.Hash("different")
	_, err = s.Execute(ctx, bad)
	requireCode(t, err, "REQUEST_ID_REUSED")
	var group sync.WaitGroup
	failures := make(chan error, 12)
	for i := 0; i < 12; i++ {
		directory := t.TempDir()
		group.Add(1)
		go func() {
			defer group.Done()
			other, _ := New(s.Directory, s.Validator)
			_, err := other.Execute(ctx, change("workspace.create", "", map[string]any{"name": "Parallel", "root": directory}))
			failures <- err
		}()
	}
	group.Wait()
	close(failures)
	for err := range failures {
		if err != nil {
			t.Fatal(err)
		}
	}
	view, err := s.Load(ctx)
	if err != nil || len(view.Snapshot.Catalog.Workspaces) != 13 {
		t.Fatal("a concurrent update was lost")
	}
}

func TestStalePlanAndRootReassociationDoNotMoveFiles(t *testing.T) {
	s, root := fixtureStore(t)
	ctx := context.Background()
	r, err := s.Execute(ctx, change("workspace.create", "", map[string]any{"name": "Default", "root": root}))
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.Join(root, "uncommitted.txt")
	_ = os.WriteFile(marker, []byte("preserve"), 0600)
	newRoot := t.TempDir()
	c := change("workspace.set-root", r.WorkspaceID, map[string]any{"root": newRoot})
	plan, err := s.Prepare(ctx, c, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Execute(ctx, change("workspace.create", "", map[string]any{"name": "Other", "root": t.TempDir()})); err != nil {
		t.Fatal(err)
	}
	_, err = s.Apply(ctx, plan.Plan.ID, domain.ID("req"), domain.Hash("stale"))
	requireCode(t, err, "PLAN_STALE")
	c.RequestID = domain.ID("req")
	if _, err = s.Execute(ctx, c); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(marker); err != nil || string(raw) != "preserve" {
		t.Fatal("root change moved or changed the old project file")
	}
	if entries, _ := os.ReadDir(newRoot); len(entries) != 0 {
		t.Fatal("root change copied project contents")
	}
	_, err = s.Execute(ctx, change("workspace.create", "", map[string]any{"name": "Overlap", "root": filepath.Dir(newRoot)}))
	requireCode(t, err, "PATH_CONFLICT")
}

func TestInterruptedWritesRecoverAndCorruptionNeverBecomesDefaults(t *testing.T) {
	for _, point := range []string{"after-intent", "after-publish"} {
		t.Run(point, func(t *testing.T) {
			s, root := fixtureStore(t)
			ctx := context.Background()
			c := change("workspace.create", "", map[string]any{"name": "Default", "root": root})
			s.Fault = func(stage string) error {
				if stage == point {
					return errors.New("simulated interruption")
				}
				return nil
			}
			if _, err := s.Execute(ctx, c); err == nil {
				t.Fatal("interruption was not injected")
			}
			s.Fault = nil
			view, err := s.Load(ctx)
			if err != nil || len(view.Snapshot.Catalog.Workspaces) != 1 {
				t.Fatal("approved intent was not recovered")
			}
			if _, err = s.Execute(ctx, c); err != nil {
				t.Fatal(err)
			}
			view, _ = s.Load(ctx)
			if len(view.Snapshot.Catalog.Workspaces) != 1 {
				t.Fatal("lost reply caused duplicate execution")
			}
			backups, err := s.Backups(ctx)
			if err != nil || len(backups) == 0 {
				t.Fatal("no recovery snapshot")
			}
			broken := []byte(`{"format":`)
			if err = os.WriteFile(filepath.Join(s.Directory, "state.json"), broken, 0600); err != nil {
				t.Fatal(err)
			}
			if _, err = s.Load(ctx); err == nil {
				t.Fatal("corrupt state was treated as empty")
			}
			if _, err = s.Execute(ctx, change("workspace.select", view.Snapshot.Catalog.Workspaces[0].ID, map[string]any{})); err == nil {
				t.Fatal("write proceeded over unreadable data")
			}
			current, _ := os.ReadFile(filepath.Join(s.Directory, "state.json"))
			if string(current) != string(broken) {
				t.Fatal("corrupt evidence was overwritten")
			}
			preview, err := s.Restore(ctx, backups[0]["id"].(string), nil, false)
			if err != nil {
				t.Fatal(err)
			}
			expected := preview["currentDigest"].(*string)
			if _, err = s.Restore(ctx, backups[0]["id"].(string), expected, true); err != nil {
				t.Fatal(err)
			}
			if _, err = s.Load(ctx); err != nil {
				t.Fatal(err)
			}
			preserved, _ := os.ReadDir(filepath.Join(s.Directory, "preserved"))
			if len(preserved) == 0 {
				t.Fatal("the original evidence was not preserved")
			}
		})
	}
}

func TestPublishedStateRequiresMatchingRecoveryBackup(t *testing.T) {
	s, root := fixtureStore(t)
	ctx := context.Background()
	s.Fault = func(stage string) error {
		if stage == "after-publish" {
			return errors.New("simulated interruption")
		}
		return nil
	}
	if _, err := s.Execute(ctx, change("workspace.create", "", map[string]any{"name": "Default", "root": root})); err == nil {
		t.Fatal("interruption was not injected")
	}
	s.Fault = nil
	statePath := filepath.Join(s.Directory, "state.json")
	published, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	digest := domain.Digest(published)
	backupPath := filepath.Join(s.Directory, snapshotName(digest))
	if err := os.WriteFile(backupPath, []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = s.Load(ctx)
	requireCode(t, err, "IO_FAILED")
	if _, err := os.Stat(filepath.Join(s.Directory, "pending.json")); err != nil {
		t.Fatalf("mismatched backup retired the pending write: %v", err)
	}
	if current, err := os.ReadFile(statePath); err != nil || domain.Digest(current) != digest {
		t.Fatalf("mismatched backup changed the published snapshot: %v", err)
	}

	if err := os.WriteFile(backupPath, published, 0600); err != nil {
		t.Fatal(err)
	}
	view, err := s.Load(ctx)
	if err != nil || view.Digest == nil || *view.Digest != digest || len(view.Snapshot.Catalog.Workspaces) != 1 {
		t.Fatalf("matching backup did not recover the published snapshot: %v", err)
	}
}

func TestFutureFieldsBlockWritesAndRestore(t *testing.T) {
	s, root := fixtureStore(t)
	ctx := context.Background()
	if _, err := s.Execute(ctx, change("workspace.create", "", map[string]any{"name": "Default", "root": root})); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(s.Directory, "state.json")
	raw, _ := os.ReadFile(file)
	var data map[string]any
	_ = json.Unmarshal(raw, &data)
	data["schemaVersion"] = 2
	future, _ := json.Marshal(data)
	_ = os.WriteFile(file, future, 0600)
	_, err := s.Load(ctx)
	requireCode(t, err, "SCHEMA_UNSUPPORTED")
	backups, _ := s.Backups(ctx)
	_, err = s.Restore(ctx, backups[0]["id"].(string), nil, false)
	requireCode(t, err, "SCHEMA_UNSUPPORTED")
	actual, _ := os.ReadFile(file)
	if string(actual) != string(future) {
		t.Fatal("unsupported bytes changed")
	}
}
