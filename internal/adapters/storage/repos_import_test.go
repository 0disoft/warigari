package storage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReposImportKeepsExistingIDsAndRegistersOnlyReviewedMetadata(t *testing.T) {
	s, root, workspace := registeredFixture(t)
	ctx := t.Context()
	const old = `repositories:
  tooling/project:
    type: git
    url: https://github.com/dev/project.git
    version: main
`
	check, err := s.ImportRepos(ctx, workspace, old, "")
	if err != nil || check.Repositories != 1 || check.Categories != 1 || check.Applied {
		t.Fatalf("first preview = %+v: %v", check, err)
	}
	original := check.Manifest.Entries[0].RepositoryID
	first, err := s.ImportRepos(ctx, workspace, old, check.Review)
	if err != nil || !first.Applied {
		t.Fatalf("first import = %+v: %v", first, err)
	}
	const next = `---
repositories:
  Tooling/project:
    type: git
    url: git@github.com:dev/project.git
    version: refs/tags/v1
  Tooling/nested/other:
    type: git
    url: ssh://git@gitlab.com/dev/group/other.git
    version: 1.5
...
`
	preview, err := s.ImportRepos(ctx, workspace, next, "")
	if err != nil || preview.Repositories != 1 || preview.Categories != 1 || preview.Existing != 1 || len(preview.Conflicts) != 0 {
		t.Fatalf("next preview = %+v: %v", preview, err)
	}
	gitlab, reused := preview.Manifest.Entries[0], preview.Manifest.Entries[1]
	if gitlab.Path != "tooling/nested/other" || gitlab.Transport != "ssh" || gitlab.Revision != "1.5" ||
		reused.RepositoryID != original || reused.Path != "tooling/project" || reused.Revision != "refs/tags/v1" {
		t.Fatalf("preview failed to preserve paths, IDs or versions: %+v", preview.Manifest.Entries)
	}
	view, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	before, _ := view.Snapshot.Find(workspace)
	if len(before.Repositories) != 1 || len(before.Categories) != 1 {
		t.Fatalf("preview changed the catalog: %+v", before)
	}
	_, err = s.ImportRepos(ctx, workspace, strings.Replace(next, "1.5", "1.6", 1), preview.Review)
	requireCode(t, err, "PLAN_STALE")
	applied, err := s.ImportRepos(ctx, workspace, next, preview.Review)
	if err != nil || !applied.Applied || applied.Manifest.Entries[0].RepositoryID != gitlab.RepositoryID {
		t.Fatalf("apply = %+v: %v", applied, err)
	}
	mapping, err := s.GitLabProject(ctx, workspace, gitlab.RepositoryID, nil, nil)
	if err != nil || mapping.Project != "dev/group/other" {
		t.Fatalf("GitLab mapping = %+v: %v", mapping, err)
	}
	if _, err := os.Stat(filepath.Join(root, "tooling")); !os.IsNotExist(err) {
		t.Fatalf("metadata import created project folders: %v", err)
	}
	repeat, err := s.ImportRepos(ctx, workspace, next, "")
	if err != nil || repeat.Repositories != 0 || repeat.Categories != 0 || repeat.Existing != 2 {
		t.Fatalf("repeat import = %+v: %v", repeat, err)
	}
	conflicting := strings.Replace(next, "dev/project.git", "dev/different.git", 1)
	blocked, err := s.ImportRepos(ctx, workspace, conflicting, "")
	if err != nil || len(blocked.Conflicts) != 1 || blocked.Conflicts[0].Reason != "different-remote" {
		t.Fatalf("conflict preview = %+v: %v", blocked, err)
	}
	_, err = s.ImportRepos(ctx, workspace, conflicting, blocked.Review)
	requireCode(t, err, "PLAN_BLOCKED")
	rows, err := s.ReviewPinnedRestore(ctx, workspace, *applied.Manifest)
	if err != nil || len(rows) != 2 || rows[0].Action != "clone" || rows[1].Action != "clone" {
		t.Fatalf("imported manifest could not use the ordinary restore planner: %+v: %v", rows, err)
	}

	document, err := encodeRepos(*applied.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	roundTrip, err := parseRepos(document)
	if err != nil || len(roundTrip) != 2 {
		t.Fatalf("export did not round-trip: %+v: %v", roundTrip, err)
	}
	for i, entry := range roundTrip {
		want := applied.Manifest.Entries[i]
		if entry.Path != want.Path || entry.Revision != want.Revision || entry.Remote != want.Remote || entry.Transport != want.Transport {
			t.Fatalf("export changed the entry: %+v; expected %+v", entry, want)
		}
	}
}

func TestReposRejectsAmbiguousOrUnsupportedDocuments(t *testing.T) {
	const plain = "repositories:\n  project:\n    type: git\n    url: https://github.com/dev/project.git\n"
	for _, example := range []struct{ name, text, code string }{
		{"duplicate key", plain + "    type: git\n", "SCHEMA_INVALID"},
		{"multiple documents", plain + "---\n" + plain, "SCHEMA_INVALID"},
		{"anchor", strings.Replace(plain, "project:", "project: &shared", 1), "SCHEMA_INVALID"},
		{"other VCS", strings.Replace(plain, "type: git", "type: svn", 1), "GIT_STRUCTURE_UNSUPPORTED"},
		{"custom host", strings.Replace(plain, "github.com", "example.invalid", 1), "GIT_STRUCTURE_UNSUPPORTED"},
		{"traversal", strings.Replace(plain, "project:", "../project:", 1), "PATH_INVALID"},
	} {
		t.Run(example.name, func(t *testing.T) {
			_, err := parseRepos(example.text)
			requireCode(t, err, example.code)
		})
	}
	manifest := RestoreManifest{Entries: []RestorePin{{Path: "project", Remote: "github.com/dev/project", Revision: strings.Repeat("a", 40)}}}
	doc, err := encodeRepos(manifest)
	if err != nil {
		t.Fatal(err)
	}
	result, err := parseRepos(doc)
	if err != nil || len(result) != 1 || result[0].Revision != manifest.Entries[0].Revision {
		t.Fatalf("exact hash was not preserved: %+v: %v", result, err)
	}
}

func TestReposImportAfterCategoryRename(t *testing.T) {
	s, _, ws := registeredFixture(t)
	ctx := t.Context()
	const input = "repositories:\n  tools/project: {type: git, url: https://github.com/dev/project.git}\n"
	register := func() string {
		t.Helper()
		preview, err := s.ImportRepos(ctx, ws, input, "")
		if err != nil || preview.Categories != 1 || preview.Repositories != 1 || len(preview.Conflicts) != 0 {
			t.Fatalf("preview: %+v %v", preview, err)
		}
		id := preview.Manifest.Entries[0].RepositoryID
		applied, err := s.ImportRepos(ctx, ws, input, preview.Review)
		if err != nil || !applied.Applied || applied.Manifest.Entries[0].RepositoryID != id {
			t.Fatalf("apply: %+v %v", applied, err)
		}
		return id
	}
	first := register()
	view, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	w, _ := view.Snapshot.Find(ws)
	category := w.Categories[0].ID
	if _, err = s.Execute(ctx, change("category.place", ws, map[string]any{"categoryId": category})); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Execute(ctx, change("category.rename", ws, map[string]any{"categoryId": category, "name": "archive"})); err != nil {
		t.Fatal(err)
	}
	second := register()
	if second == first {
		t.Fatal("reused the moved repository ID")
	}
	for folder, want := range map[string]string{"archive": first, "tools": second} {
		result, err := s.ImportRepos(ctx, ws, strings.Replace(input, "tools/", folder+"/", 1), "")
		if err != nil || result.Existing != 1 || result.Manifest.Entries[0].RepositoryID != want {
			t.Fatalf("%s: %+v %v", folder, result, err)
		}
	}
}
