package storage

import (
	"fmt"
	"testing"

	"warigari/internal/domain"
)

// A downloaded catalog without a local root isolates path work from Git and disk probes.
func BenchmarkRestoreProfilePlacementPaths(b *testing.B) {
	w := domain.Workspace{ID: domain.ID("ws")}
	category := domain.Category{ID: domain.ID("cat"), Name: "Projects"}
	w.Categories = []domain.Category{category}
	var pins []domain.RestoreProfileEntry
	for i := 0; i < 2048; i++ {
		name := fmt.Sprintf("project-%04d", i)
		source := &domain.RepositorySource{ID: domain.ID("src"), Origin: &domain.ProjectRemote{Provider: "github", Project: "fixture/" + name}}
		repo := domain.Repository{ID: domain.ID("repo"), DirectoryName: name, CategoryID: &category.ID, Source: source}
		w.Repositories = append(w.Repositories, repo)
		if i < 128 {
			pins = append(pins, domain.RestoreProfileEntry{PlacementID: repo.ID, SourceID: source.ID, Role: "origin"})
		}
	}
	var view View
	view.Snapshot.Catalog.Workspaces = []domain.Workspace{w}
	placements := profilePlacements(view.Snapshot.Catalog)
	s := &Store{}
	ctx := b.Context()
	b.ReportAllocs()
	for b.Loop() {
		paths := profileReviewPaths{}
		for i, pin := range pins {
			row, _ := s.inspectProfilePlacement(ctx, view, paths, placements[pin.PlacementID], pin, false)
			if row.Path != "Projects/"+w.Repositories[i].DirectoryName || row.Problem == nil || row.Problem.Code != "RESOURCE_NOT_FOUND" {
				b.Fatal(row)
			}
		}
	}
}

// Each apply step reads a fresh catalog. Measure just the placement lookup
// for 128 approved items spread across 2,048 repositories.
func BenchmarkRestoreProfileApplyLookup(b *testing.B) {
	var catalog domain.Catalog
	var items []RestoreProfileItem
	for i := 0; i < 4; i++ {
		w := domain.Workspace{ID: domain.ID("ws")}
		for j := 0; j < 512; j++ {
			repo := domain.Repository{ID: domain.ID("repo"), DirectoryName: fmt.Sprintf("project-%04d", j)}
			w.Repositories = append(w.Repositories, repo)
			if j%16 == 15 {
				var item RestoreProfileItem
				item.WorkspaceID, item.PlacementID = w.ID, repo.ID
				items = append(items, item)
			}
		}
		catalog.Workspaces = append(catalog.Workspaces, w)
	}
	b.ReportAllocs()
	for b.Loop() {
		for i := range items {
			item := &items[i]
			placement := item.currentPlacement(catalog)
			if placement.Workspace != item.WorkspaceID || placement.Repo.ID != item.PlacementID {
				b.Fatal("unexpected placement")
			}
		}
	}
}
