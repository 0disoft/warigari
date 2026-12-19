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
