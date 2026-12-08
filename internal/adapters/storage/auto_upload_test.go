package storage

import (
	"context"
	"testing"
)

func TestAutomaticCatalogUploadConsentAndConflicts(t *testing.T) {
	ctx := context.Background()
	f := syncRemotes(t)
	a, root := syncDevice(t, f)
	b, bRoot := syncDevice(t, f)
	workspace, _, repo := sourceCatalog(t, a, root, f)
	connectSync(t, a)
	connectSync(t, b)

	status := func(s *Store) CatalogAutoUpload {
		t.Helper()
		value, err := s.CatalogAutoUpload(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	set := func(s *Store, enabled bool) CatalogAutoUpload {
		t.Helper()
		value, err := s.SetCatalogAutoUpload(ctx, status(s).Connection, enabled)
		if err != nil || value.Enabled != enabled {
			t.Fatalf("set automatic upload = %+v, %v", value, err)
		}
		return value
	}
	edit := func(s *Store, description string) {
		t.Helper()
		if _, err := s.Execute(ctx, change("repo.edit", workspace, map[string]any{"repositoryId": repo, "description": description})); err != nil {
			t.Fatal(err)
		}
	}
	if got := status(a); got.Enabled || got.Connection == "" || got.HasBase || got.Revision != "" {
		t.Fatalf("new connection should default to off: %+v", got)
	}
	if got := set(a, true); got.HasBase || got.Revision != "" {
		t.Fatalf("first upload must remain manual: %+v", got)
	}
	if _, err := a.AutoUpload(ctx, ""); err == nil || f.Pushes != 0 {
		t.Fatalf("first upload was admitted: %d pushes, %v", f.Pushes, err)
	}
	syncChange(t, a, "sync.upload", map[string]any{})
	syncChange(t, b, "sync.download", map[string]any{})

	edit(a, "First automatic upload")
	old := status(a).Revision
	if old == "" {
		t.Fatal("local catalog edit did not produce a pending revision")
	}
	set(a, false)
	set(a, true)
	changed := status(a).Revision
	if old == changed {
		t.Fatal("renewed consent reused the old revision")
	}
	_, err := a.AutoUpload(ctx, old)
	requireCode(t, err, "PLAN_STALE")
	uploaded, err := a.AutoUpload(ctx, changed)
	if err != nil || uploaded.State != "uploaded" || uploaded.Commit == "" || f.Pushes != 2 || status(a).Revision != "" {
		t.Fatalf("expected one automatic upload: %+v, %v, %d pushes", uploaded, err, f.Pushes)
	}
	ops, err := a.SyncOperations(ctx, "", "list")
	if err != nil {
		t.Fatal(err)
	}
	automatic := 0
	for _, op := range ops {
		if op.Trigger() == "automatic" && op.Plan.Command == "sync.upload" && op.Accepted && op.Commit == uploaded.Commit {
			automatic++
		}
	}
	if automatic != 1 || status(b).Enabled {
		t.Fatalf("automatic upload was not recorded once or consent leaked to another device: %d", automatic)
	}

	syncChange(t, b, "sync.download", map[string]any{})
	edit(a, "Conflicting local edit")
	if _, err := b.Execute(ctx, change("workspace.attach", workspace, map[string]any{"root": bRoot})); err != nil {
		t.Fatal(err)
	}
	edit(b, "Conflicting remote edit")
	syncChange(t, b, "sync.upload", map[string]any{})
	pending := status(a).Revision
	result, err := a.AutoUpload(ctx, pending)
	if err != nil || result.State != "conflict" || f.Pushes != 3 || status(a).Revision != pending {
		t.Fatalf("conflict modified the catalog: %+v, %v, %d pushes", result, err, f.Pushes)
	}
}
