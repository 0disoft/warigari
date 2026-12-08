package storage

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"testing"

	"warigari/internal/domain"
)

func TestCatalogGitLabSharesSelectedMappingsAndReviewsCheckout(t *testing.T) {
	ctx := t.Context()
	remote := syncRemotes(t)
	source, root := syncDevice(t, remote)
	target, targetRoot := syncDevice(t, remote)
	created, err := source.Execute(ctx, change("workspace.create", "", map[string]any{"name": "Development", "root": root}))
	if err != nil {
		t.Fatal(err)
	}
	workspace := created.WorkspaceID
	for _, name := range []string{"first", "second", "private"} {
		dir := filepath.Join(root, name)
		initRepository(t, dir)
		gitFixture(t, dir, "remote", "add", "origin", "https://gitlab.com/fixture/"+name+".git")
		if _, err := source.Execute(ctx, change("repo.add", workspace, map[string]any{"relativePath": name, "categoryId": nil})); err != nil {
			t.Fatal(err)
		}
	}
	view, err := source.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	w, _ := view.Snapshot.Find(workspace)
	ids := map[string]string{}
	for _, repo := range w.Repositories {
		ids[repo.DirectoryName] = repo.ID
	}
	set := func(device *Store, name, previous, project string) {
		t.Helper()
		if _, err := device.GitLabProject(ctx, workspace, ids[name], &project, &previous); err != nil {
			t.Fatal(err)
		}
	}
	for name := range ids {
		set(source, name, "", "fixture/"+name)
	}
	connectSync(t, source)
	choose := func(name string) map[string]any { return map[string]any{"gitLabRepositoryIds": []string{ids[name]}} }
	firstUpload := syncChange(t, source, "sync.upload", choose("first"))
	catalog := gitFixture(t, remote.Catalog, "show", firstUpload.Commit+":catalog.json")
	var v1 domain.Catalog
	if json.Unmarshal([]byte(catalog), &v1) != nil || v1.Version != 1 {
		t.Fatalf("catalog format changed: %s", catalog)
	}
	blob := func(commit string) string {
		t.Helper()
		return gitFixture(t, remote.Catalog, "show", commit+":"+catalogGitLabFile)
	}
	var document catalogGitLabDocument
	if err := json.Unmarshal([]byte(blob(firstUpload.Commit)), &document); err != nil || len(document.Entries) != 1 ||
		document.Entries[0].RepositoryID != ids["first"] {
		t.Fatalf("unexpected first upload: %+v, %v", document, err)
	}
	secondUpload := syncChange(t, source, "sync.upload", choose("second"))
	shared := blob(secondUpload.Commit)
	if err := json.Unmarshal([]byte(shared), &document); err != nil || len(document.Entries) != 2 {
		t.Fatalf("unexpected second upload: %+v, %v", document, err)
	}
	for _, entry := range document.Entries {
		if entry.WorkspaceID != workspace || !slices.Contains([]string{ids["first"], ids["second"]}, entry.RepositoryID) {
			t.Fatalf("unselected or mis-scoped entry: %+v", entry)
		}
	}
	plain := syncChange(t, source, "sync.upload", map[string]any{})
	if got := blob(plain.Commit); got != shared {
		t.Fatalf("ordinary upload modified GitLab mappings: %s", got)
	}
	plan, err := source.SyncPrepare(ctx, change("sync.upload", "", choose("private")), true)
	if err != nil {
		t.Fatal(err)
	}
	gitFixture(t, filepath.Join(root, "private"), "remote", "set-url", "origin", "https://gitlab.com/fixture/changed.git")
	set(source, "private", "fixture/private", "fixture/changed")
	_, err = source.SyncApply(ctx, plan, domain.ID("req"), domain.Hash("stale mapping upload"))
	requireCode(t, err, "PLAN_STALE")

	connectSync(t, target)
	syncChange(t, target, "sync.download", map[string]any{})
	if _, err := target.Execute(ctx, change("workspace.attach", workspace, map[string]any{"root": targetRoot})); err != nil {
		t.Fatal(err)
	}
	set(target, "second", "", "previous/second")
	preview := func() GitLabTransferReview {
		t.Helper()
		review, err := target.ImportCatalogGitLab(ctx, workspace, "", nil)
		if err != nil || len(review.Entries) != 2 || len(review.Applied) != 0 {
			t.Fatalf("import preview: %+v, %v", review, err)
		}
		return review
	}
	state := func(review GitLabTransferReview, name string) string {
		t.Helper()
		for _, row := range review.Entries {
			if row.RepositoryID == ids[name] {
				return row.State
			}
		}
		t.Fatalf("missing review row for %s", name)
		return ""
	}
	empty := preview()
	if state(empty, "first") != "ready" || state(empty, "second") != "different" {
		t.Fatalf("wrong review on an empty device: %+v", empty)
	}
	checkout := filepath.Join(targetRoot, "first")
	initRepository(t, checkout)
	unrelated := "https://gitlab.com/unrelated/first.git"
	gitFixture(t, checkout, "remote", "add", "origin", unrelated)
	_, err = target.ImportCatalogGitLab(ctx, workspace, empty.Review, []string{ids["first"]})
	requireCode(t, err, "PLAN_STALE")
	blocked := preview()
	if state(blocked, "first") != "checkout-mismatch" {
		t.Fatalf("unrelated checkout passed review: %+v", blocked)
	}
	_, err = target.ImportCatalogGitLab(ctx, workspace, blocked.Review, []string{ids["second"], ids["first"]})
	requireCode(t, err, "PLAN_BLOCKED")
	if got := gitFixture(t, checkout, "remote", "get-url", "origin"); got != unrelated {
		t.Fatalf("the checkout's remote changed to %q", got)
	}
	gitFixture(t, checkout, "remote", "set-url", "origin", "https://gitlab.com/fixture/first.git")
	review := preview()
	if state(review, "first") != "ready" {
		t.Fatalf("matching checkout failed review: %+v", review)
	}
	result, err := target.ImportCatalogGitLab(ctx, workspace, review.Review, []string{ids["first"]})
	if err != nil || !slices.Equal(result.Applied, []string{ids["first"]}) {
		t.Fatalf("import apply: %+v, %v", result, err)
	}
	final := preview()
	if state(final, "first") != "unchanged" || state(final, "second") != "different" {
		t.Fatalf("import changed an unapproved mapping: %+v", final)
	}
}
