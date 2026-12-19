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
