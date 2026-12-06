package storage

import (
	"fmt"
	"path/filepath"
	"testing"

	"warigari/internal/domain"
)

func TestRestoreInventorySelectsBeforePathVerification(t *testing.T) {
	for _, size := range []int{100, 500, 1000} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			workspace := domain.Workspace{}
			bindings := make(map[string]*domain.Binding, size)
			for i := range size {
				id := fmt.Sprintf("repo-%04d", i)
				workspace.Repositories = append(workspace.Repositories, domain.Repository{ID: id, DirectoryName: fmt.Sprintf("project-%04d", i)})
				bindings[id] = &domain.Binding{ActualPath: fmt.Sprintf("checkouts/local-%04d", i)}
			}
			first := selectRestorePage(workspace, bindings, "", 1, false, nil)
			if first.Total != size || first.Page != 1 || len(first.Repositories) != restorePageSize || first.Repositories[0].ID != "repo-0000" {
				t.Fatalf("first inventory page: %+v", first)
			}
			second := selectRestorePage(workspace, bindings, "", 2, false, nil)
			if len(second.Repositories) != restorePageSize || second.Repositories[0].ID != "repo-0008" {
				t.Fatalf("second inventory page: %+v", second)
			}
			selected := []string{"repo-0001", "repo-0042"}
			search := selectRestorePage(workspace, bindings, "LOCAL-0042", 99, true, selected)
			if search.Total != 1 || search.Page != 1 || len(search.Repositories) != 1 || search.Repositories[0].ID != selected[1] {
				t.Fatalf("filtered inventory page: %+v", search)
			}
			empty := selectRestorePage(workspace, bindings, "", 1, true, nil)
			if empty.Total != 0 || empty.PageCount != 1 || empty.Repositories == nil || len(empty.Repositories) != 0 {
				t.Fatalf("empty selected inventory: %+v", empty)
			}
		})
	}
}

func TestRestoreViewsRequireTheRecordedRepositoryRemote(t *testing.T) {
	for _, host := range []string{"github.com", "gitlab.com"} {
		t.Run(host, func(t *testing.T) {
			ctx := t.Context()
			s, root, workspace := registeredFixture(t)
			checkout := filepath.Join(root, "project")
			initRepository(t, checkout)
			project, empty := "org/project", ""
			url := "https://" + host + "/" + project + ".git"
			gitFixture(t, checkout, "remote", "add", "origin", url)
			if _, err := s.Execute(ctx, change("repo.add", workspace, map[string]any{"relativePath": "project", "categoryId": nil})); err != nil {
				t.Fatal(err)
			}
			view, err := s.Load(ctx)
			if err != nil {
				t.Fatal(err)
			}
			catalog, _ := view.Snapshot.Find(workspace)
			repository := catalog.Repositories[0].ID
			if host == "gitlab.com" {
				if _, err := s.GitLabProject(ctx, workspace, repository, &project, &empty); err != nil {
					t.Fatal(err)
				}
			}
			saved, err := s.RestoreProjects(ctx, workspace, &empty, []string{repository})
			if err != nil {
				t.Fatal(err)
			}
			assertViews := func(verified bool) {
				t.Helper()
				state, action := "conflict", "attention"
				if verified {
					state, action = "connected", "connected"
				}
				inventory, err := s.RestoreInventory(ctx, workspace, "", 1, false, nil)
				if err != nil || len(inventory.Repositories) != 1 || inventory.Repositories[0].State != state ||
					inventory.Repositories[0].IdentityVerified != verified {
					t.Errorf("inventory expected %s, got %+v: %v", state, inventory.Repositories, err)
				}
				selection, err := s.RestoreProjects(ctx, workspace, nil, nil)
				if err != nil || len(selection.Entries) != 1 || selection.Entries[0].State != state {
					t.Errorf("selection expected %s, got %+v: %v", state, selection.Entries, err)
				}
				review, err := s.ReviewSavedRestore(ctx, workspace, saved.Revision)
				if err != nil || len(review.Projects) != 1 || review.Projects[0].Action != action ||
					review.Projects[0].State != state || len(review.CloneGroups) != 0 {
					t.Errorf("review expected %s, got %+v: %v", action, review.Projects, err)
				}
			}
			assertViews(true)
			gitFixture(t, checkout, "remote", "set-url", "origin", "https://"+host+"/different/project.git")
			assertViews(false)
			gitFixture(t, checkout, "remote", "set-url", "origin", url)
			assertViews(true)
		})
	}
}
