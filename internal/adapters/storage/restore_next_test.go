package storage

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"warigari/internal/domain"
)

func TestRestoreNextChoosesMatchingCheckoutAndProtectsOccupiedPath(t *testing.T) {
	store, root, workspace, repository := gitWorkspace(t)
	checkout := filepath.Join(root, "project")
	gitFixture(t, checkout, "remote", "set-url", "origin", "https://github.com/fixture/project.git")
	gitFixture(t, checkout, "switch", "-c", "unfinished")
	if err := os.WriteFile(filepath.Join(checkout, "draft.txt"), []byte("keep this draft"), 0600); err != nil {
		t.Fatal(err)
	}
	existing := filepath.Join(root, "work")
	if err := os.Rename(checkout, existing); err != nil {
		t.Fatal(err)
	}
	if err := store.locked(t.Context(), true, func(data *os.Root) error {
		view, err := store.loadBase(data, false)
		if err != nil {
			return err
		}
		target := domain.Clone(view.Snapshot)
		catalog, local := target.Find(workspace)
		catalog.Repositories[0].GitHub = &domain.GitHub{Host: "github.com", Owner: "fixture", Name: "project"}
		local.Bindings = []domain.Binding{}
		return store.commit(data, view, target)
	}); err != nil {
		t.Fatal(err)
	}

	preferred, err := store.NextPreferredRestoreActions(t.Context(), workspace, "", []string{repository})
	if err != nil || len(preferred.Actions) != 1 || preferred.Actions[0].Kind != "scan-incomplete" ||
		preferred.Actions[0].AlternativeClone || len(preferred.CloneGroups) != 0 {
		t.Fatalf("checking only the expected path suggested a clone: %+v: %v", preferred, err)
	}
	guidance, err := store.NextRestoreActions(t.Context(), workspace, "", []string{repository})
	if err != nil || len(guidance.Actions) != 1 || guidance.Actions[0].Kind != "choose-checkout" || len(guidance.CloneGroups) != 0 {
		t.Fatalf("existing checkout guidance = %+v: %v", guidance, err)
	}
	group := guidance.Review.Projects[0].CheckoutGroup
	matches := guidance.Review.Checkouts[group]
	if len(matches) != 1 || matches[0].Path != "work" || matches[0].Branch == nil || *matches[0].Branch != "unfinished" ||
		matches[0].Dirty == nil || !*matches[0].Dirty || matches[0].DirectoryIdentity == "" {
		t.Fatalf("existing checkout lost its branch, dirty status, or identity: %+v", matches)
	}
	overview, err := store.ReviewRestoreOverview(t.Context(), workspace, "", []string{repository}, false)
	if err != nil || len(overview.Rows) != 1 || overview.Rows[0].State != "bind" ||
		overview.Rows[0].Remote != "github.com/fixture/project" || len(overview.Rows[0].Checkouts) != 1 ||
		overview.Rows[0].Checkouts[0].Path != "work" || !*overview.Rows[0].Checkouts[0].Dirty {
		t.Fatalf("overview lost checkout evidence: %+v: %v", overview, err)
	}
	if err := store.Validator.CheckTyped("restore-overview", overview, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(existing, checkout); err != nil {
		t.Fatal(err)
	}
	preferred, err = store.NextPreferredRestoreActions(t.Context(), workspace, "", []string{repository})
	if err != nil || len(preferred.Actions) != 1 || preferred.Actions[0].Kind != "choose-checkout" ||
		preferred.Actions[0].AlternativeClone || len(preferred.CloneGroups) != 0 {
		t.Fatalf("expected path checkout guidance = %+v: %v", preferred, err)
	}
	if found := preferred.Review.Checkouts[group]; len(found) != 1 || found[0].Path != "project" || found[0].Dirty == nil || !*found[0].Dirty {
		t.Fatalf("expected path checkout lost its evidence: %+v", found)
	}
	if err := os.Rename(checkout, filepath.Join(t.TempDir(), "work")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(checkout, 0700); err != nil {
		t.Fatal(err)
	}
	note := filepath.Join(checkout, "local.txt")
	if err := os.WriteFile(note, []byte("keep this file"), 0600); err != nil {
		t.Fatal(err)
	}
	guidance, err = store.NextRestoreActions(t.Context(), workspace, "", []string{repository})
	if err != nil || len(guidance.Actions) != 1 || guidance.Actions[0].Kind != "review-placement" ||
		len(guidance.CloneGroups) != 0 || guidance.Review.Projects[0].Problem == nil {
		t.Fatalf("occupied path guidance = %+v: %v", guidance, err)
	}
	if contents, err := os.ReadFile(note); err != nil || string(contents) != "keep this file" {
		t.Fatalf("review changed an occupied path: %q: %v", contents, err)
	}
}

func TestRestoreNextUsesOnlyUnfinishedJournalEvidence(t *testing.T) {
	review := SavedRestoreReview{
		Projects: []SavedRestoreReviewRow{
			{RestoreSelectionEntry: RestoreSelectionEntry{ID: "active"}, Action: "clone"},
			{RestoreSelectionEntry: RestoreSelectionEntry{ID: "retry"}, Action: "clone"},
			{RestoreSelectionEntry: RestoreSelectionEntry{ID: "interrupted"}, Action: "clone"},
		},
		CloneGroups: [][]string{{"active", "retry", "interrupted"}},
	}
	progress := []RestoreProgressGroup{
		{OperationID: "active-op", State: "running", Items: []RestoreProgressItem{{ID: "active", State: "needs-review", recoverable: true}}},
		{OperationID: "failed-op", State: "needs-review", Items: []RestoreProgressItem{{ID: "retry", State: "remaining"}}},
		{OperationID: "interrupted-op", State: "partial", Items: []RestoreProgressItem{{ID: "interrupted", State: "needs-review", recoverable: true}}},
		{State: "needs-review", Items: []RestoreProgressItem{{ID: "interrupted", State: "needs-review"}}},
	}
	got := restoreNextActions(review, progress)
	want := []RestoreNextAction{
		{RepositoryID: "active", Kind: "wait-for-restore", OperationID: "active-op"},
		{RepositoryID: "retry", Kind: "preview-clone"},
		{RepositoryID: "interrupted", Kind: "review-recovery", OperationID: "interrupted-op"},
	}
	if !slices.Equal(got, want) {
		t.Fatalf("guidance = %+v; want %+v", got, want)
	}
	if groups := restoreNextCloneGroups(review, got); len(groups) != 1 || !slices.Equal(groups[0], []string{"retry"}) {
		t.Fatalf("clone groups included unresolved work: %v", groups)
	}
}
