package domain

import (
	"strings"
	"testing"
)

func TestRestoreProfileRevisionMergesAndRejectsRewrittenHistory(t *testing.T) {
	v, err := DefaultValidator()
	if err != nil {
		t.Fatal(err)
	}
	base := UpgradeCatalog(EmptyCatalog(), nil)
	pin := RestoreProfileEntry{PlacementID: ID("repo"), SourceID: ID("src"), Role: "origin", Commit: strings.Repeat("a", 40)}
	first := NewRestoreProfileRevision("", "Development", []RestoreProfileEntry{pin})
	profile := RestoreProfile{ID: ID("prf"), Revisions: []RestoreProfileRevision{first}}
	base.Profiles = []RestoreProfile{profile}
	after := func(name string) Catalog {
		next := base.Canonical()
		next.Profiles[0].Revisions = []RestoreProfileRevision{first, NewRestoreProfileRevision(first.Revision, name, first.Entries)}
		return next
	}
	local, remote := after("Local"), after("Remote")
	merged, conflicts, err := MergeCatalog(base, base, local, nil, v)
	if err != nil || len(conflicts) != 0 || Hash(merged) != Hash(local) {
		t.Fatalf("unilateral profile change was lost: %+v, %v", merged, err)
	}
	_, conflicts, err = MergeCatalog(base, local, remote, nil, v)
	if err != nil || len(conflicts) != 1 || conflicts[0].EntityID != profile.ID {
		t.Fatalf("concurrent profile revisions did not conflict: %+v, %v", conflicts, err)
	}
	merged, conflicts, err = MergeCatalog(base, local, remote, map[string]string{conflicts[0].ID: "use-remote"}, v)
	if err != nil || len(conflicts) != 0 || Hash(merged) != Hash(remote) {
		t.Fatalf("reviewed revision history was lost: %+v, %v", merged, err)
	}
	local.Profiles[0].Revisions[1].Name = "Tampered"
	if err := v.CheckTyped("catalog", local, nil); err == nil {
		t.Fatal("accepted a profile revision whose content no longer matches its digest")
	}
}
