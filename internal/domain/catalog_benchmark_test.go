package domain

import (
	"fmt"
	"testing"
)

func benchmarkCatalog(n int) Catalog {
	category := Category{ID: "cat_00000000-0000-4000-8000-000000000001", Name: "projects"}
	workspace := Workspace{ID: "ws_00000000-0000-4000-8000-000000000001", Name: "Development", Scan: Scan{Disabled: []string{}, Patterns: []string{}}, Categories: []Category{category}, Repositories: make([]Repository, n)}
	for i := range workspace.Repositories {
		name := fmt.Sprintf("project-%04d", i)
		workspace.Repositories[i] = Repository{ID: fmt.Sprintf("repo_00000000-0000-4000-8000-%012x", i), CategoryID: &category.ID, DirectoryName: name, GitHub: &GitHub{Host: "github.com", Owner: "developer", Name: name}, Tags: []string{"tools", "work"}}
	}
	return Catalog{Format: "warigari.catalog", Version: 1, Workspaces: []Workspace{workspace}}
}

func BenchmarkCatalogRevision(b *testing.B) {
	for _, n := range []int{114, 2000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			snapshot := Snapshot{Catalog: benchmarkCatalog(n)}
			b.ReportAllocs()
			for b.Loop() {
				snapshot.CatalogRevision()
			}
		})
	}
}

func BenchmarkCatalogChanges(b *testing.B) {
	for _, n := range []int{114, 2000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			before := benchmarkCatalog(n)
			after := Clone(before)
			after.Workspaces[0].Repositories[n-1].Description = "updated"
			b.ReportAllocs()
			for b.Loop() {
				if got := CatalogChanges(before, after); got != (CatalogChangeCounts{Changed: 1}) {
					b.Fatalf("unexpected catalog changes: %+v", got)
				}
			}
		})
	}
}

func BenchmarkSnapshotRefreshWithBindings(b *testing.B) {
	for _, n := range []int{114, 2000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			catalog := benchmarkCatalog(n)
			workspace := catalog.Workspaces[0]
			revision := Hash(catalog)
			bindings := make([]Binding, len(workspace.Repositories))
			for i, repo := range workspace.Repositories {
				identity := Hash(repo.ID)
				bindings[i] = Binding{EntityID: repo.ID, Kind: "repository", ActualPath: "projects/" + repo.DirectoryName,
					AppliedRevision: &revision, DirectoryIdentity: &identity}
			}
			snapshot := Snapshot{Catalog: catalog, Local: LocalState{ActiveID: &workspace.ID, Workspaces: []LocalWorkspace{{
				WorkspaceID: workspace.ID, Root: "/fixture", TargetRevision: &revision, Bindings: bindings, Diagnostics: []Diagnostic{},
			}}}}
			b.ReportAllocs()
			for b.Loop() {
				next := snapshot
				next.Refresh()
			}
		})
	}
}

func BenchmarkCatalogSemantics(b *testing.B) {
	for _, n := range []int{114, 2000} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			data, err := Encode(benchmarkCatalog(n))
			if err != nil {
				b.Fatal(err)
			}
			doc, err := Parse(data)
			if err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				if issues := semantic("catalog", object(doc), nil); len(issues) != 0 {
					b.Fatal(issues)
				}
			}
		})
	}
}
