package storage

import (
	"path/filepath"
	"slices"
	"testing"

	"warigari/internal/domain"
)

func TestGitLabTransferBetweenDevicesReviewsAndApprovesByID(t *testing.T) {
	ctx := t.Context()
	validator, err := domain.DefaultValidator()
	if err != nil {
		t.Fatal(err)
	}
	repos := []domain.Repository{}
	for _, name := range []string{"add", "replace", "github", "missing", "excluded"} {
		repos = append(repos, domain.Repository{ID: domain.ID("repo"), DirectoryName: name})
	}
	workspace := domain.Workspace{ID: domain.ID("ws"), Name: "Portable", Categories: []domain.Category{}, Repositories: repos,
		Scan: domain.Scan{Disabled: []string{}, Patterns: []string{}}}
	device := func(workspace domain.Workspace) *Store {
		t.Helper()
		s, err := New(filepath.Join(t.TempDir(), "data"), validator)
		if err != nil {
			t.Fatal(err)
		}
		document, err := domain.ExportWorkspace(workspace, "")
		if err != nil {
			t.Fatal(err)
		}
		raw, err := domain.Encode(document)
		if err != nil {
			t.Fatal(err)
		}
		plan, err := s.ImportWorkspace(ctx, raw, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.ImportWorkspace(ctx, raw, plan.Review); err != nil {
			t.Fatal(err)
		}
		return s
	}
	source := device(workspace)
	set := func(s *Store, id, current, value string) {
		t.Helper()
		if _, err := s.GitLabProject(ctx, workspace.ID, id, &value, &current); err != nil {
			t.Fatal(err)
		}
	}
	for _, repo := range repos {
		set(source, repo.ID, "", "team/subgroup/"+repo.DirectoryName)
	}
	ids := []string{repos[0].ID, repos[1].ID, repos[2].ID, repos[3].ID}
	doc, err := source.ExportGitLabTransfer(ctx, workspace.ID, ids)
	if err != nil || len(doc.Entries) != 4 || slices.ContainsFunc(doc.Entries, func(entry GitLabTransferEntry) bool { return entry.RepositoryID == repos[4].ID }) {
		t.Fatalf("selective export = %+v: %v", doc, err)
	}
	targetWorkspace := workspace
	targetWorkspace.Repositories = slices.Clone(repos[:3])
	targetWorkspace.Repositories[2].GitHub = &domain.GitHub{Host: "github.com", Owner: "fixture", Name: "other"}
	target := device(targetWorkspace)
	set(target, repos[1].ID, "", "previous/project")
	raw, err := domain.Encode(doc)
	if err != nil {
		t.Fatal(err)
	}
	observe := func() GitLabTransferReview {
		t.Helper()
		review, err := target.ImportGitLabTransfer(ctx, workspace.ID, raw, "", nil)
		if err != nil {
			t.Fatal(err)
		}
		return review
	}
	states := func(review GitLabTransferReview) map[string]string {
		state := map[string]string{}
		for _, entry := range review.Entries {
			state[entry.RepositoryID] = entry.State
		}
		return state
	}
	plan := observe()
	for i, expected := range []string{"ready", "different", "github", "missing"} {
		if got := states(plan)[ids[i]]; got != expected {
			t.Fatalf("state of %s = %q, want %q", ids[i], got, expected)
		}
	}
	_, err = target.ImportGitLabTransfer(ctx, workspace.ID, raw, plan.Review, []string{ids[0], ids[2]})
	requireCode(t, err, "PLAN_BLOCKED")
	if got := states(observe())[ids[0]]; got != "ready" {
		t.Fatalf("blocked selection changed a mapping: %q", got)
	}
	set(target, ids[1], "previous/project", "newer/project")
	_, err = target.ImportGitLabTransfer(ctx, workspace.ID, raw, plan.Review, []string{ids[0]})
	requireCode(t, err, "PLAN_STALE")
	plan = observe()
	applied, err := target.ImportGitLabTransfer(ctx, workspace.ID, raw, plan.Review, []string{ids[0]})
	if err != nil || !slices.Equal(applied.Applied, []string{ids[0]}) {
		t.Fatalf("selective apply = %+v: %v", applied, err)
	}
	fresh := observe()
	if got := states(fresh); got[ids[0]] != "unchanged" || got[ids[1]] != "different" {
		t.Fatalf("unexpected post-import states: %+v", got)
	}
	if _, err := target.ImportGitLabTransfer(ctx, workspace.ID, raw, fresh.Review, []string{ids[0]}); err != nil {
		t.Fatalf("reimporting the same mapping failed: %v", err)
	}
	standard, err := target.ExportWorkspace(ctx, workspace.ID, "")
	if err != nil || standard.Version != 1 {
		t.Fatalf("workspace format was changed: %+v: %v", standard, err)
	}
}

func TestGitLabTransferRechecksBoundCheckoutAfterReview(t *testing.T) {
	ctx := t.Context()
	target, root, workspaceID := registeredFixture(t)
	checkout := filepath.Join(root, "project")
	original, proposed, empty := "fixture/previous", "fixture/approved", ""
	remote := func(project string) string { return "https://gitlab.com/" + project + ".git" }
	initRepository(t, checkout)
	gitFixture(t, checkout, "remote", "add", "origin", remote(original))
	if _, err := target.Execute(ctx, change("repo.add", workspaceID, map[string]any{"relativePath": "project", "categoryId": nil})); err != nil {
		t.Fatal(err)
	}
	view, err := target.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	w, local := view.Snapshot.Find(workspaceID)
	if w == nil || len(w.Repositories) != 1 {
		t.Fatalf("expected a registered checkout: %+v", w)
	}
	id := w.Repositories[0].ID
	if local == nil || binding(local, id) == nil {
		t.Fatal("import fixture has no bound checkout")
	}
	if _, err := target.GitLabProject(ctx, workspaceID, id, &original, &empty); err != nil {
		t.Fatal(err)
	}
	raw, err := domain.Encode(GitLabTransfer{Format: gitLabTransferFormat, Version: 1,
		Entries: []GitLabTransferEntry{{RepositoryID: id, Project: proposed}}})
	if err != nil {
		t.Fatal(err)
	}
	preview := func(want string) GitLabTransferReview {
		t.Helper()
		review, err := target.ImportGitLabTransfer(ctx, workspaceID, raw, "", nil)
		if err != nil || len(review.Entries) != 1 || review.Entries[0].Current != original || review.Entries[0].State != want {
			t.Fatalf("expected %s review with the original mapping: %+v, %v", want, review, err)
		}
		return review
	}

	gitFixture(t, checkout, "remote", "set-url", "origin", remote(proposed))
	review := preview("different")
	// Only the checkout changes. The catalog and device mapping stay as reviewed.
	gitFixture(t, checkout, "remote", "set-url", "origin", remote(original))
	rejected, err := target.ImportGitLabTransfer(ctx, workspaceID, raw, review.Review, []string{id})
	requireCode(t, err, "PLAN_STALE")
	if len(rejected.Applied) != 0 {
		t.Fatalf("a stale approval applied mappings: %v", rejected.Applied)
	}
	blocked := preview("checkout-mismatch")
	_, err = target.ImportGitLabTransfer(ctx, workspaceID, raw, blocked.Review, []string{id})
	requireCode(t, err, "PLAN_BLOCKED")
	mapping, err := target.GitLabProject(ctx, workspaceID, id, nil, nil)
	if err != nil || mapping.Project != original || gitFixture(t, checkout, "remote", "get-url", "origin") != remote(original) {
		t.Fatalf("the rejected transfer modified the mapping or remote: %+v, %v", mapping, err)
	}
}
