package domain

import (
	"encoding/json"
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
