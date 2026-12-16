package domain

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"
)

func mergeFixture(t *testing.T) Catalog {
	t.Helper()
	var c Catalog
	raw := []byte(`{"format":"warigari.catalog","schemaVersion":1,"workspaces":[{"id":"ws_00000000-0000-4000-8000-000000000001","name":"Default","scan":{"defaultExclusionsDisabled":[],"ignorePatterns":[]},"categories":[{"id":"cat_00000000-0000-4000-8000-000000000001","parentId":null,"name":"Work"}],"repositories":[]}]}`)
	if e := json.Unmarshal(raw, &c); e != nil {
		t.Fatal(e)
	}
	return c
}
func TestFlattenPreservesPortableFieldValues(t *testing.T) {
	c := mergeFixture(t)
	w := &c.Workspaces[0]
	w.Scan.Disabled = nil
	w.Repositories = []Repository{
		{ID: "repo", DirectoryName: "project", CategoryID: &w.Categories[0].ID,
			GitHub: &GitHub{Host: "github.com", Owner: "owner", Name: "project"}, Tags: []string{"z", "a"}},
		{ID: "empty", DirectoryName: "empty"},
	}
	fields := flatten(c)
	var want map[string]map[string]any
	raw := `{
		"ws_00000000-0000-4000-8000-000000000001":{"kind":"workspace","name":"Default","scan":{"defaultExclusionsDisabled":null,"ignorePatterns":[]}},
		"cat_00000000-0000-4000-8000-000000000001":{"kind":"category","workspaceId":"ws_00000000-0000-4000-8000-000000000001","name":"Work","parentId":null},
		"repo":{"kind":"repository","workspaceId":"ws_00000000-0000-4000-8000-000000000001","directoryName":"project","github":{"host":"github.com","owner":"owner","name":"project"},"categoryId":"cat_00000000-0000-4000-8000-000000000001","tags":["a","z"]},
		"empty":{"kind":"repository","workspaceId":"ws_00000000-0000-4000-8000-000000000001","directoryName":"empty","github":null,"categoryId":null}
	}`
	if err := json.Unmarshal([]byte(raw), &want); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(fields, want) {
		t.Fatalf("flattened catalog fields = %#v, want %#v", fields, want)
	}
}

func TestCatalogChangesCountsChangedEntitiesOnce(t *testing.T) {
	before := mergeFixture(t)
	before.Workspaces[0].Repositories = []Repository{
		{ID: "kept", DirectoryName: "local", Tags: []string{"x", "a"}},
		{ID: "removed", DirectoryName: "legacy"},
	}
	after := Clone(before)
	after.Workspaces[0].Categories[0].Name = "Renamed"
	after.Workspaces[0].Repositories[0].Tags = []string{"a", "x"}
	after.Workspaces[0].Repositories[1] = Repository{ID: "added", DirectoryName: "new"}
	want := CatalogChangeCounts{Added: 1, Changed: 1, Removed: 1}
	if got := CatalogChanges(before, after); got != want {
		t.Fatalf("CatalogChanges = %+v, want %+v", got, want)
	}
}

func TestCatalogMergeIndependentEditsConflictsAndDeletion(t *testing.T) {
	v, e := DefaultValidator()
	if e != nil {
		t.Fatal(e)
	}
	base := mergeFixture(t)
	l, r := Clone(base), Clone(base)
	l.Workspaces[0].Name = "Laptop"
	r.Workspaces[0].Categories[0].Name = "Company"
	target, conflicts, e := MergeCatalog(base, l, r, nil, v)
	if e != nil || len(conflicts) != 0 || target.Workspaces[0].Name != "Laptop" || target.Workspaces[0].Categories[0].Name != "Company" {
		t.Fatal(target, conflicts, e)
	}
	l.Workspaces[0].Categories[0].Name = "Personal"
	target, conflicts, e = MergeCatalog(base, l, r, nil, v)
	if e != nil || len(conflicts) != 1 {
		t.Fatal(conflicts, e)
	}
	chosen := map[string]string{conflicts[0].ID: "use-remote"}
	target, conflicts, e = MergeCatalog(base, l, r, chosen, v)
	if e != nil || len(conflicts) != 0 || target.Workspaces[0].Categories[0].Name != "Company" || target.Workspaces[0].Name != "Laptop" {
		t.Fatal(target, conflicts, e)
	}
	l = Clone(base)
	l.Workspaces[0].Categories = []Category{}
	_, conflicts, e = MergeCatalog(base, l, r, nil, v)
	if e != nil || len(conflicts) != 1 || conflicts[0].Code != "DELETE_MODIFY_CONFLICT" {
		t.Fatal(conflicts, e)
	}
	r = Clone(base)
	r.Workspaces[0].Categories = append(r.Workspaces[0].Categories, Category{ID: "cat_00000000-0000-4000-8000-000000000002", ParentID: &r.Workspaces[0].Categories[0].ID, Name: "New"})
	_, conflicts, e = MergeCatalog(base, l, r, nil, v)
	if e != nil || len(conflicts) == 0 || conflicts[len(conflicts)-1].Field != "catalog" {
		t.Fatal("missing parent was silently lost", conflicts, e)
	}
}

func TestCatalogMergeRepositoryRemote(t *testing.T) {
	v, err := DefaultValidator()
	if err != nil {
		t.Fatal(err)
	}
	base := mergeFixture(t)
	base.Workspaces[0].Repositories = []Repository{{
		ID:            "repo_00000000-0000-4000-8000-000000000001",
		DirectoryName: "project",
		GitHub:        &GitHub{Host: "github.com", Owner: "example", Name: "project"},
	}}
	local, remote := Clone(base), Clone(base)
	left := &local.Workspaces[0].Repositories[0]
	right := &remote.Workspaces[0].Repositories[0]
	left.DirectoryName = "renamed"
	right.CategoryID = &remote.Workspaces[0].Categories[0].ID
	left.GitHub.Owner = "new-owner"
	right.GitHub.Owner = "new-owner"

	target, conflicts, err := MergeCatalog(base, local, remote, nil, v)
	if err != nil || len(conflicts) != 0 {
		t.Fatal(conflicts, err)
	}
	got := target.Workspaces[0].Repositories[0]
	if got.DirectoryName != left.DirectoryName || got.CategoryID == nil ||
		*got.CategoryID != *right.CategoryID || got.GitHub == nil || *got.GitHub != *right.GitHub {
		t.Fatalf("unexpected merged repository: %+v", got)
	}

	right.GitHub = nil
	_, conflicts, err = MergeCatalog(base, local, remote, nil, v)
	if err != nil || len(conflicts) != 1 || conflicts[0].Field != "github" || conflicts[0].Remote != nil {
		t.Fatal(conflicts, err)
	}
}

func TestCatalogMergeRepositoryMetadata(t *testing.T) {
	v, err := DefaultValidator()
	if err != nil {
		t.Fatal(err)
	}
	base := mergeFixture(t)
	base.Workspaces[0].Repositories = []Repository{{
		ID: "repo_00000000-0000-4000-8000-000000000001", DirectoryName: "project",
	}}
	local, remote := Clone(base), Clone(base)
	local.Workspaces[0].Repositories[0].Tags = []string{"oss", "cli"}
	remote.Workspaces[0].Repositories[0].Description = "Workspace tool"
	merged, conflicts, err := MergeCatalog(base, local, remote, nil, v)
	if err != nil || len(conflicts) != 0 {
		t.Fatal(conflicts, err)
	}
	got := merged.Workspaces[0].Repositories[0]
	if !slices.Equal(got.Tags, []string{"cli", "oss"}) || got.Description != "Workspace tool" {
		t.Fatalf("metadata changes did not merge: %+v", got)
	}

	local, remote = Clone(merged), Clone(merged)
	local.Workspaces[0].Repositories[0].Tags = []string{"oss", "cli"}
	remote.Workspaces[0].Repositories[0].Tags = nil
	cleared, conflicts, err := MergeCatalog(merged, local, remote, nil, v)
	if err != nil || len(conflicts) != 0 || len(cleared.Workspaces[0].Repositories[0].Tags) != 0 {
		t.Fatal("tag order must not conflict with clearing tags", conflicts, err)
	}

	local.Workspaces[0].Repositories[0].Tags = []string{"go"}
	_, conflicts, err = MergeCatalog(merged, local, remote, nil, v)
	if err != nil || len(conflicts) != 1 || conflicts[0].Field != "tags" {
		t.Fatal("concurrent tag replacements require a choice", conflicts, err)
	}
	resolved, conflicts, err := MergeCatalog(merged, local, remote, map[string]string{conflicts[0].ID: "keep-local"}, v)
	if err != nil || len(conflicts) != 0 || !slices.Equal(resolved.Workspaces[0].Repositories[0].Tags, []string{"go"}) {
		t.Fatal("explicit tag choice was not kept", conflicts, err)
	}
}

func TestConcurrentValidMovesCannotMergeIntoACycle(t *testing.T) {
	v, _ := DefaultValidator()
	base := mergeFixture(t)
	base.Workspaces[0].Categories = append(base.Workspaces[0].Categories, Category{ID: "cat_00000000-0000-4000-8000-000000000002", Name: "Personal"})
	l, r := Clone(base), Clone(base)
	l.Workspaces[0].Categories[0].ParentID = &l.Workspaces[0].Categories[1].ID
	r.Workspaces[0].Categories[1].ParentID = &r.Workspaces[0].Categories[0].ID
	_, conflicts, e := MergeCatalog(base, l, r, nil, v)
	if e != nil || len(conflicts) != 1 || conflicts[0].Field != "catalog" {
		t.Fatal("concurrent cycle was not exposed", conflicts, e)
	}
	target, conflicts, e := MergeCatalog(base, l, r, map[string]string{conflicts[0].ID: "use-remote"}, v)
	if e != nil || len(conflicts) != 0 || v.CheckTyped("catalog", target, nil) != nil {
		t.Fatal(target, conflicts, e)
	}
}

func TestCatalogDeltaOrderAndRemoval(t *testing.T) {
	a := Catalog{Version: 1, Workspaces: []Workspace{{ID: "b", Name: "B"}, {ID: "a", Name: "A"}}}
	b := Catalog{Version: 1, Workspaces: []Workspace{{ID: "a", Name: "Z"}}}
	total, rows := CatalogDiff(a, b, 1)
	if total.Changed != 1 || total.Removed != 1 || len(rows) != 1 || rows[0].ID != "a" || rows[0].Before != "A" || rows[0].After != "Z" || rows[0].Fields[0] != "name" {
		t.Fatal(total, rows)
	}
}
