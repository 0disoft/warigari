package storage

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"warigari/internal/domain"
)

func TestAutomaticCatalogDownload(t *testing.T) {
	ctx := context.Background()
	f := syncRemotes(t)
	a, aroot := syncDevice(t, f)
	b, broot := syncDevice(t, f)
	ws, category, repo := sourceCatalog(t, a, aroot, f)
	connectSync(t, a)
	connectSync(t, b)

	check := func(want string) {
		t.Helper()
		got, err := b.AutoDownload(ctx)
		if err != nil || got.State != want {
			t.Fatalf("automatic download = %+v, %v; want %q", got, err, want)
		}
	}
	edit := func(store *Store, fields map[string]any) {
		t.Helper()
		fields["repositoryId"] = repo
		if _, err := store.Execute(ctx, change("repo.edit", ws, fields)); err != nil {
			t.Fatal(err)
		}
	}
	load := func() View {
		t.Helper()
		view, err := b.Load(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return view
	}
	check("no-catalog") // The first upload has not happened.
	syncChange(t, a, "sync.upload", map[string]any{})
	check("applied")
	if _, err := b.Execute(ctx, change("workspace.attach", ws, map[string]any{"root": broot})); err != nil {
		t.Fatal(err)
	}
	if _, err := b.Execute(ctx, change("category.place", ws, map[string]any{"categoryId": category})); err != nil {
		t.Fatal(err)
	}

	if _, err := a.Execute(ctx, change("category.rename", ws, map[string]any{"categoryId": category, "name": "Clients"})); err != nil {
		t.Fatal(err)
	}
	edit(a, map[string]any{"description": "Remote description"})
	edit(b, map[string]any{"tags": []any{"local-edit"}})
	syncChange(t, a, "sync.upload", map[string]any{})
	check("applied")
	applied := load()
	workspace, _ := applied.Snapshot.Find(ws)
	if workspace.Categories[0].Name != "Clients" || workspace.Repositories[0].Description != "Remote description" ||
		!slices.Equal(workspace.Repositories[0].Tags, []string{"local-edit"}) {
		t.Fatalf("automatic download did not preserve the independent changes: %+v", workspace)
	}
	if entries, err := os.ReadDir(broot); err != nil || len(entries) != 2 || entries[0].Name() != ".warigari" || entries[1].Name() != "Work" {
		t.Fatalf("automatic download changed the receiving layout: %v, %v", entries, err)
	}
	if entries, err := os.ReadDir(filepath.Join(broot, "Work")); err != nil || len(entries) != 0 {
		t.Fatalf("automatic download changed project files: %v, %v", entries, err)
	}

	run := b.Git.Run
	var fetches int
	b.Git.Run = func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
		if tool == "git" && slices.Contains(args, "fetch") {
			fetches++
		}
		return run(ctx, tool, dir, args...)
	}
	check("current")
	if fetches != 0 || domain.Hash(load().Snapshot) != domain.Hash(applied.Snapshot) {
		t.Fatal("an unchanged remote head was fetched or applied")
	}

	edit(a, map[string]any{"description": "Remote edit"})
	edit(b, map[string]any{"description": "Unpublished local edit"})
	syncChange(t, a, "sync.upload", map[string]any{})
	beforeConflict := load()
	check("conflict")
	check("conflict")
	if domain.Hash(load().Snapshot) != domain.Hash(beforeConflict.Snapshot) {
		t.Fatal("an automatic download changed the snapshot despite the conflict")
	}
	ops, err := b.SyncOperations(ctx, "", "list")
	if err != nil || len(ops) != 3 || f.Pushes != 3 {
		t.Fatalf("expected the connection and two accepted downloads, and only the three explicit pushes: %d operations, %d pushes, %v", len(ops), f.Pushes, err)
	}
	plans, err := b.SyncPlans(ctx)
	if err != nil || len(plans) != 1 {
		t.Fatalf("automatic checks created manual review plans: %d plans, %v", len(plans), err)
	}
	preview, err := b.SyncPrepare(ctx, change("sync.download", "", map[string]any{}), true)
	if err != nil || preview.State != "blocked" || len(preview.Conflicts) == 0 {
		t.Fatalf("the conflict was unavailable for manual review: %s, %v", preview.State, err)
	}
}

func TestAutomaticCatalogDownloadMatchesLiteralBranch(t *testing.T) {
	f := syncRemotes(t)
	writer, root := syncDevice(t, f)
	reader, _ := syncDevice(t, f)
	ws, _, _ := sourceCatalog(t, writer, root, f)
	connectSync(t, writer)
	connectSync(t, reader)
	syncChange(t, writer, "sync.upload", map[string]any{})
	first, err := reader.AutoDownload(t.Context())
	if err != nil || first.State != "applied" || first.Commit == "" {
		t.Fatal(first, err)
	}

	addCategory(t, writer, ws, "Clients", nil)
	syncChange(t, writer, "sync.upload", map[string]any{})
	latest := gitFixture(t, f.Catalog, "rev-parse", "refs/heads/main")
	if latest == first.Commit {
		t.Fatal("fixture did not advance main")
	}
	// This distinct branch sorts after main and points to the accepted commit.
	const sibling = "main\u00a0"
	gitFixture(t, f.Catalog, "update-ref", "refs/heads/"+sibling, first.Commit)
	got, err := reader.AutoDownload(t.Context())
	if err != nil || got.State != "applied" || got.Commit != latest {
		t.Errorf("main should advance to %s, got %+v, %v", latest, got, err)
	}
	for _, branch := range []string{sibling, "release\u3000candidate"} {
		gitFixture(t, f.Catalog, "update-ref", "refs/heads/"+branch, first.Commit)
		plan, err := reader.SyncPrepare(t.Context(), change("sync.connect", "", map[string]any{
			"repository": map[string]any{"host": "github.com", "owner": "developer", "name": "catalog"},
			"branch":     branch,
		}), false)
		if err != nil || plan.RemoteHead != first.Commit {
			t.Errorf("literal branch %q: head=%s, err=%v", branch, plan.RemoteHead, err)
		}
	}
}
