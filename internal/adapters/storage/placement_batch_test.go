package storage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"warigari/internal/domain"
)

func TestCategoryBatchCreatesSharedParentsAndResumesSafely(t *testing.T) {
	ctx := context.Background()
	s, root, workspace := registeredFixture(t)
	parent, first, second := domain.ID("cat"), domain.ID("cat"), domain.ID("cat")
	err := s.locked(ctx, true, func(data *os.Root) error {
		view, err := s.load(data, true)
		if err != nil {
			return err
		}
		target := domain.Clone(view.Snapshot)
		w, _ := target.Find(workspace)
		w.Categories = []domain.Category{
			{ID: parent, Name: "Projects"},
			{ID: first, Name: "Core", ParentID: &parent},
			{ID: second, Name: "Tools", ParentID: &parent},
			{ID: domain.ID("cat"), Name: "Unselected", ParentID: &parent},
		}
		return s.commit(data, view, target)
	})
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.Prepare(ctx, change("category.place", workspace, map[string]any{"categoryIds": []string{second, first}}), true)
	if err != nil || p.Plan.State != "ready" {
		t.Fatal(p.Plan.State, p.Plan.Conflicts, err)
	}
	paths := []string{}
	for _, action := range p.Plan.Actions {
		if action["kind"] == "mkdir" {
			paths = append(paths, action["path"].(string))
		}
	}
	if !slices.Equal(paths, []string{"Projects", "Projects/Core", "Projects/Tools"}) {
		t.Fatal("unexpected planned folders", paths)
	}
	if _, err := os.Stat(filepath.Join(root, "Projects")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("preview must not create a directory", err)
	}

	s.Fault = func(point string) error {
		if point == "after-file-checkpoint" {
			return errors.New("simulated interruption")
		}
		return nil
	}
	if _, err := s.Apply(ctx, p.Plan.ID, domain.ID("req"), domain.Hash("batch-place")); err == nil {
		t.Fatal("expected interruption after the first folder")
	}
	s.Fault = nil
	view, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, local := view.Snapshot.Find(workspace)
	if binding(local, parent).ActualPath != "Projects" || binding(local, first).AppliedRevision != nil {
		t.Fatal("a staged child must not be reported as placed after publishing only the parent")
	}
	for _, name := range []string{"Core", "Tools"} {
		if _, err := os.Stat(filepath.Join(root, "Projects", name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatal("only the parent should be published", name, err)
		}
	}
	if _, err := s.Operate(ctx, p.File.OperationID, "resume"); err != nil {
		t.Fatal(err)
	}
	for _, folder := range paths {
		if info, err := os.Stat(filepath.Join(root, folder)); err != nil || !info.IsDir() {
			t.Fatal(folder, err)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "Projects", "Unselected")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("only explicitly selected folders and ancestors may be created", err)
	}
}
