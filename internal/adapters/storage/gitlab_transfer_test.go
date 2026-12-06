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
