package cli

import (
	"strings"
	"testing"
)

func TestProfileOverviewShowsLocalWorkAndReview(t *testing.T) {
	var out strings.Builder
	data := map[string]any{
		"profileId": "fixture", "review": "digest", "rows": []any{
			map[string]any{"state": "attention", "path": "project", "savedBranch": "main", "revision": "saved", "currentHead": "local",
				"comparison": map[string]any{"relation": "ahead", "localOnly": 2, "savedOnly": 0},
				"checkouts":  []any{map[string]any{"branch": "work", "dirty": true}},
				"next":       map[string]any{"kind": "attention"}},
			map[string]any{"state": "attention", "path": "partial", "comparison": map[string]any{"relation": "unknown"}},
		},
	}
	handled, err := formatHumanOutput(&out, "profile.restore-overview", data)
	if !handled || err != nil {
		t.Fatalf("format: %v %v", handled, err)
	}
	for _, want := range []string{"Saved: saved main", "Local: local work · local changes", "ahead · local only 2 · saved only 0", "Local vs saved: unknown\n", "Review: digest"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in %q", want, out.String())
		}
	}
}

func TestSessionComparisonPrintsCountsWithoutApproval(t *testing.T) {
	var out strings.Builder
	handled, err := formatHumanOutput(&out, "profile.restore-overview", map[string]any{
		"profileId": "fixture", "handoff": map[string]any{"batchId": "batch", "counts": map[string]int{"excluded": 1}, "setupId": "setup", "setupState": "waiting"},
		"rows": []any{map[string]any{"state": "attention", "handoffState": "excluded", "path": "project"}},
	})
	if !handled || err != nil || strings.Contains(out.String(), "Review:") {
		t.Fatal(out.String(), err)
	}
	for _, want := range []string{"Batch batch", "matched 0", "mismatched 0", "unlinked 0", "excluded 1", "unverified 0", "Setup setup · waiting", "[excluded]", "wrgr session review fixture"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in %q", want, out.String())
		}
	}
}
