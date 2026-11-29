package storage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"warigari/internal/domain"
)

func TestPlanCancellationAndRevalidation(t *testing.T) {
	s, root := fixtureStore(t)
	ctx := context.Background()
	c := change("workspace.create", "", map[string]any{"name": "Default", "root": root})
	p, err := s.Prepare(ctx, c, true)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Cancel(ctx, p.Plan.ID); err != nil {
		t.Fatal(err)
	}
	if err = s.Cancel(ctx, p.Plan.ID); err != nil {
		t.Fatal(err)
	}
	_, err = s.Apply(ctx, p.Plan.ID, domain.ID("req"), domain.Hash("cancelled"))
	requireCode(t, err, "PLAN_BLOCKED")
	c.RequestID = domain.ID("req")
	p, err = s.Prepare(ctx, c, true)
	if err != nil {
		t.Fatal(err)
	}
	// Keep the old directory alive so the replacement cannot reuse its identity.
	if err = os.Rename(root, root+"-old"); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(root, 0700); err != nil {
		t.Fatal(err)
	}
	_, err = s.Apply(ctx, p.Plan.ID, domain.ID("req"), domain.Hash("replaced"))
	requireCode(t, err, "PLAN_STALE")
	c.RequestID = domain.ID("req")
	p, err = s.Prepare(ctx, c, true)
	if err != nil {
		t.Fatal(err)
	}
	p.Plan.Actions = p.Plan.Actions[1:]
	p.Plan.Actions[0]["dependsOn"] = []string{}
	raw, _ := domain.Encode(p)
	if err = os.WriteFile(filepath.Join(s.Directory, "plans", p.Plan.ID+".json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	_, err = s.Apply(ctx, p.Plan.ID, domain.ID("req"), domain.Hash("modified"))
	requireCode(t, err, "PLAN_BLOCKED")
}

func TestBoundFoldersRemainAccurateAndBlockImplicitRetargeting(t *testing.T) {
	s, root := fixtureStore(t)
	ctx := context.Background()
	r, err := s.Execute(ctx, change("workspace.create", "", map[string]any{"name": "Default", "root": root}))
	if err != nil {
		t.Fatal(err)
	}
	view, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	id := domain.ID("cat")
	w, local := view.Snapshot.Find(r.WorkspaceID)
	w.Categories = append(w.Categories, domain.Category{ID: id, Name: "Existing", ParentID: nil})
	local.Bindings = append(local.Bindings, domain.Binding{EntityID: id, Kind: "category", ActualPath: "Existing", AppliedRevision: nil})
	view.Snapshot.Refresh()
	raw, _ := domain.Encode(view.Snapshot)
	if err = os.WriteFile(filepath.Join(s.Directory, "state.json"), raw, 0600); err != nil {
		t.Fatal(err)
	}
	view, err = s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if view.Snapshot.Local.Workspaces[0].Bindings[0].ActualPath != "Existing" {
		t.Fatal("binding changed")
	}
	_, err = s.Execute(ctx, change("workspace.set-root", r.WorkspaceID, map[string]any{"root": t.TempDir()}))
	requireCode(t, err, "USER_SELECTION_REQUIRED")
}

func TestMissingOrUnknownStateNeverTriggersInitialization(t *testing.T) {
	for _, kind := range []string{"missing", "unknown-field", "duplicate-field", "symlink", "bad-journal"} {
		t.Run(kind, func(t *testing.T) {
			s, root := fixtureStore(t)
			ctx := context.Background()
			_, err := s.Execute(ctx, change("workspace.create", "", map[string]any{"name": "Default", "root": root}))
			if err != nil {
				t.Fatal(err)
			}
			file := filepath.Join(s.Directory, "state.json")
			raw, _ := os.ReadFile(file)
			switch kind {
			case "missing":
				err = os.Remove(file)
			case "unknown-field":
				raw = append([]byte(`{"future":true,`), raw[1:]...)
				err = os.WriteFile(file, raw, 0600)
			case "duplicate-field":
				raw = append([]byte(`{"schemaVersion":1,`), raw[1:]...)
				err = os.WriteFile(file, raw, 0600)
			case "bad-journal":
				err = os.WriteFile(filepath.Join(s.Directory, "pending.json"), []byte("broken"), 0600)
			case "symlink":
				if runtime.GOOS == "windows" {
					t.Skip("symlink privileges are not assumed")
				}
				other := filepath.Join(t.TempDir(), "preserve")
				_ = os.WriteFile(other, raw, 0600)
				_ = os.Remove(file)
				err = os.Symlink(other, file)
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err = s.Load(ctx); err == nil {
				t.Fatal("invalid data accepted")
			}
			if _, err = s.Execute(ctx, change("workspace.create", "", map[string]any{"name": "Other", "root": t.TempDir()})); err == nil {
				t.Fatal("invalid data overwritten")
			}
			actual, err := os.ReadFile(file)
			if kind == "missing" {
				if !errors.Is(err, os.ErrNotExist) {
					t.Fatal("missing state was initialized")
				}
			} else if err != nil || string(actual) != string(raw) {
				t.Fatal("original state changed")
			}
		})
	}
}

func TestRecoveryIsDigestGuardedAndDoesNotReplayRolledBackRequests(t *testing.T) {
	s, root := fixtureStore(t)
	ctx := context.Background()
	_, err := s.Execute(ctx, change("workspace.create", "", map[string]any{"name": "Default", "root": root}))
	if err != nil {
		t.Fatal(err)
	}
	backups, _ := s.Backups(ctx)
	chosen := backups[0]["id"].(string)
	second := change("workspace.create", "", map[string]any{"name": "Later", "root": t.TempDir()})
	if _, err = s.Execute(ctx, second); err != nil {
		t.Fatal(err)
	}
	preview, err := s.Restore(ctx, chosen, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	expected := preview["currentDigest"].(*string)
	third := change("workspace.create", "", map[string]any{"name": "Third", "root": t.TempDir()})
	if _, err = s.Execute(ctx, third); err != nil {
		t.Fatal(err)
	}
	_, err = s.Restore(ctx, chosen, expected, true)
	requireCode(t, err, "PLAN_STALE")
	preview, err = s.Restore(ctx, chosen, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	expected = preview["currentDigest"].(*string)
	// The newest receipt survives in state.json even when its backup is missing.
	if err = os.Remove(filepath.Join(s.Directory, snapshotName(*expected))); err != nil {
		t.Fatal(err)
	}
	s.Fault = func(stage string) error {
		if stage == "recovery-intent" {
			return errors.New("crash")
		}
		return nil
	}
	if _, err = s.Restore(ctx, chosen, expected, true); err == nil {
		t.Fatal("recovery interruption missing")
	}
	s.Fault = nil
	view, err := s.Load(ctx)
	if err != nil || len(view.Snapshot.Catalog.Workspaces) != 1 {
		t.Fatal("approved recovery did not complete", err)
	}
	_, err = s.Execute(ctx, second)
	requireCode(t, err, "USER_SELECTION_REQUIRED")
	if _, err = s.Execute(ctx, third); err == nil {
		view, loadErr := s.Load(ctx)
		t.Fatalf("replayed request recreated a workspace after recovery: count=%d err=%v", len(view.Snapshot.Catalog.Workspaces), loadErr)
	}
	requireCode(t, err, "USER_SELECTION_REQUIRED")
}

func TestRootAliasesAndPrivateStorageOverlap(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink privileges are not assumed")
	}
	s, root := fixtureStore(t)
	alias := filepath.Join(t.TempDir(), "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	if _, _, err := VerifyRoot(alias, s.Directory, []string{root}); err == nil {
		t.Fatal("physical duplicate root accepted")
	}
	privateAlias := filepath.Join(t.TempDir(), "private-alias")
	if err := os.Symlink(root, privateAlias); err != nil {
		t.Fatal(err)
	}
	_, _, err := VerifyRoot(root, filepath.Join(privateAlias, "not-created"), nil)
	requireCode(t, err, "PATH_CONFLICT")
}
