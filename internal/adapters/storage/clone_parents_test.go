package storage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"warigari/internal/adapters/gitclient"
	"warigari/internal/domain"
)

func cloneParentFixture(t *testing.T, transport *syncFixture) (*Store, string, string, []string) {
	t.Helper()
	s, root, workspace := registeredFixture(t)
	s.Git = transport.client(t)
	projects, tools, workspaceTools := domain.ID("cat"), domain.ID("cat"), domain.ID("cat")
	github := &domain.GitHub{Host: "github.com", Owner: "developer", Name: "project"}
	repositories := []domain.Repository{
		{ID: domain.ID("repo"), DirectoryName: "first", CategoryID: &workspaceTools, GitHub: github},
		{ID: domain.ID("repo"), DirectoryName: "second", CategoryID: &workspaceTools, GitHub: github},
		{ID: domain.ID("repo"), DirectoryName: "unselected", CategoryID: &tools, GitHub: github},
	}
	err := s.locked(context.Background(), true, func(data *os.Root) error {
		base, err := s.load(data, true)
		if err != nil {
			return err
		}
		draft := domain.Clone(base.Snapshot)
		w, _ := draft.Find(workspace)
		w.Categories = append(w.Categories,
			domain.Category{ID: projects, Name: "Projects"},
			domain.Category{ID: tools, Name: "Tools", ParentID: &projects},
			domain.Category{ID: workspaceTools, Name: "Workspace", ParentID: &tools},
			domain.Category{ID: domain.ID("cat"), Name: "Unrelated", ParentID: &projects},
		)
		w.Repositories = append(w.Repositories, repositories...)
		return s.commit(data, base, draft)
	})
	if err != nil {
		t.Fatal(err)
	}
	return s, root, workspace, []string{repositories[0].ID, repositories[1].ID}
}

func TestCloneCreatesReviewedParentFolders(t *testing.T) {
	ctx := context.Background()
	remote := syncRemotes(t)
	folders := []string{"Projects", "Projects/Tools", "Projects/Tools/Workspace"}

	t.Run("shared parents", func(t *testing.T) {
		s, root, workspace, ids := cloneParentFixture(t, remote)
		p, err := s.GitPrepare(ctx, change("repo.clone", workspace, map[string]any{"repositoryIds": ids, "concurrency": 2}), true)
		if err != nil || len(p.Targets) != 2 {
			t.Fatal(p.Targets, err)
		}
		for _, target := range p.Targets {
			if target.Error != nil || !slices.Equal(target.CreateParents, folders) {
				t.Fatalf("unexpected parent plan: %+v", target)
			}
		}
		if _, err := os.Lstat(filepath.Join(root, "Projects")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("preview created a folder: %v", err)
		}
		batch, err := s.GitApply(ctx, p, domain.ID("req"), domain.Hash("create shared parents"))
		if err != nil || batch.State != "succeeded" {
			reportCloneFailure(t, batch)
			t.Fatal(batch.State, err)
		}
		if len(batch.Items[0].ParentStageIdentities)+len(batch.Items[1].ParentStageIdentities) != len(folders) {
			t.Fatal("the shared chain must be created once")
		}
		view, err := s.Load(ctx)
		if err != nil {
			t.Fatal(err)
		}
		w, local := view.Snapshot.Find(workspace)
		categories := cloneCategoryPaths(w, domain.WorkspacePaths(*w))
		for _, folder := range folders {
			b := binding(local, categories[folder])
			if b == nil || b.ActualPath != folder || b.DirectoryIdentity == nil {
				t.Fatalf("missing binding for %s", folder)
			}
		}
		for _, name := range []string{"first", "second"} {
			if _, err := os.Stat(filepath.Join(root, folders[2], name, "committed.txt")); err != nil {
				t.Fatal(err)
			}
		}
		for _, unselected := range []string{"Projects/Unrelated", "Projects/Tools/unselected"} {
			if _, err := os.Lstat(filepath.Join(root, unselected)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("unselected work appeared at %s: %v", unselected, err)
			}
		}
	})

	t.Run("occupied parent", func(t *testing.T) {
		s, root, workspace, ids := cloneParentFixture(t, remote)
		c := change("repo.clone", workspace, map[string]any{"repositoryIds": ids[:1]})
		p, err := s.GitPrepare(ctx, c, true)
		if err != nil || p.Targets[0].Error != nil {
			t.Fatal(p.Targets, err)
		}
		client := s.Git
		s.Git = &gitclient.Client{Run: func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
			out, err := client.Run(ctx, tool, dir, args...)
			if err == nil && slices.Contains(args, "clone") {
				folder := filepath.Join(root, "Projects")
				if err = os.Mkdir(folder, 0755); err == nil {
					err = os.WriteFile(filepath.Join(folder, "preserve"), []byte("existing"), 0600)
				}
			}
			return out, err
		}}
		batch, err := s.GitApply(ctx, p, domain.ID("req"), domain.Hash("occupied parent"))
		if err != nil || batch.State != "failed" || batch.Items[0].Error == nil || batch.Items[0].Error.Code != "PATH_CONFLICT" {
			t.Fatal(batch.State, batch.Items, err)
		}
		if raw, err := os.ReadFile(filepath.Join(root, "Projects", "preserve")); err != nil || string(raw) != "existing" {
			t.Fatalf("occupied folder was changed: %v", err)
		}
		if _, err := os.Lstat(filepath.Join(root, "Projects", "Tools")); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("modified an unverified parent: %v", err)
		}
		fresh, err := s.GitPrepare(ctx, change(c.Command, workspace, c.Arguments), false)
		if err != nil || fresh.Targets[0].Error == nil || fresh.Targets[0].Error.Code != "PATH_CONFLICT" {
			t.Fatal(fresh.Targets, err)
		}
	})

	t.Run("interrupted publication", func(t *testing.T) {
		s, root, workspace, ids := cloneParentFixture(t, remote)
		p, err := s.GitPrepare(ctx, change("repo.clone", workspace, map[string]any{"repositoryIds": ids[:1]}), true)
		if err != nil {
			t.Fatal(err)
		}
		s.Fault = func(point string) error {
			if point == "before-intent" {
				return domain.Fail("INTERRUPTED", "Fixture interruption after moving the staged tree.")
			}
			return nil
		}
		batch, err := s.GitApply(ctx, p, domain.ID("req"), domain.Hash("interrupted tree publication"))
		if err != nil || batch.State != "failed" || len(batch.Items[0].ParentStageIdentities) != len(folders) {
			t.Fatal(batch.State, batch.Items, err)
		}
		s.Fault = nil
		s.Git = &gitclient.Client{Run: func(context.Context, string, string, ...string) ([]byte, error) {
			t.Error("recovery replayed Git")
			return nil, errors.New("unexpected Git invocation")
		}}
		if _, err := os.Stat(filepath.Join(root, folders[2], "first", "committed.txt")); err != nil {
			t.Fatal(err)
		}
		recovered, err := s.GitOperations(ctx, batch.ID, "show")
		if err != nil || len(recovered) != 1 || recovered[0].State != "succeeded" || !recovered[0].Items[0].Published {
			t.Fatal(recovered, err)
		}
		view, err := s.Load(ctx)
		if err != nil {
			t.Fatal(err)
		}
		w, local := view.Snapshot.Find(workspace)
		categories := cloneCategoryPaths(w, domain.WorkspacePaths(*w))
		for _, folder := range folders {
			if b := binding(local, categories[folder]); b == nil || b.ActualPath != folder || b.DirectoryIdentity == nil {
				t.Fatalf("missing recovered binding for %s", folder)
			}
		}
		if binding(local, ids[0]) == nil {
			t.Fatal("missing recovered clone binding")
		}
	})
}
