package domain

import (
	"encoding/json"
	"os"
	"strings"
	"testing"
)

func TestCatalogV2SharesSourceAndMergesIndependentPlacementChange(t *testing.T) {
	raw, err := os.ReadFile("../../contracts/examples/catalog-v2.json")
	if err != nil {
		t.Fatal(err)
	}
	v, err := DefaultValidator()
	if err != nil {
		t.Fatal(err)
	}
	var base Catalog
	if err := json.Unmarshal(raw, &base); err != nil {
		t.Fatal(err)
	}
	if err := v.CheckTyped("catalog", base, nil); err != nil {
		t.Fatal(err)
	}
	a, b := Clone(base), Clone(base)
	a.Workspaces[0].Repositories[0].DirectoryName = "renamed"
	for i := range b.Workspaces[0].Repositories {
		b.Workspaces[0].Repositories[i].Source.Upstream.Project = "upstream/renamed"
	}
	result, conflicts, err := MergeCatalog(base, a, b, nil, v)
	if err != nil || len(conflicts) != 0 {
		t.Fatalf("merge: %+v, %v", conflicts, err)
	}
	placements := result.Workspaces[0].Repositories
	if got := WorkspacePaths(result.Workspaces[0])[placements[0].ID]; got != "renamed" {
		t.Fatalf("merged path = %q", got)
	}
	if placements[0].Source.ID != placements[1].Source.ID || placements[1].Source.Upstream.Project != "upstream/renamed" {
		t.Fatalf("merge split or lost shared source: %+v", placements)
	}
	invalid := strings.Replace(string(raw), "\"sourceId\": \"src_00000000-0000-4000-8000-000000000001\"", "\"sourceId\": \"src_00000000-0000-4000-8000-000000000099\"", 1)
	if _, err := v.CheckBytes("catalog", []byte(invalid), nil); err == nil {
		t.Fatal("a dangling source reference passed validation")
	}
}

func TestCatalogGitLabPathBoundaries(t *testing.T) {
	for _, tc := range []struct {
		path  string
		valid bool
	}{
		{"org/sub_group/tool-1.0", true},
		{"Org/sub_group/tool", false},
		{"org/tool.git", false},
		{"org/sub./tool", false},
		{"org/a..b/tool", false},
		{"org//tool", false},
		{"tool", false},
		{strings.Repeat("a/", 20) + "tool", true},
		{strings.Repeat("a/", 21) + "tool", false},
		{"org/" + strings.Repeat("a", 255), true},
		{"org/" + strings.Repeat("a", 256), false},
	} {
		if got := validProjectRemote(ProjectRemote{Provider: "gitlab", Project: tc.path}); got != tc.valid {
			t.Errorf("catalog path %q: got %v, want %v", tc.path, got, tc.valid)
		}
	}
}
