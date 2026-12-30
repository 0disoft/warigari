package storage

import (
	"fmt"
	"os"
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
			first, _ := selectRestorePage(workspace, bindings, nil, "", 1, false, nil)
			if first.Total != size || first.Page != 1 || len(first.Repositories) != restorePageSize || first.Repositories[0].ID != "repo-0000" {
				t.Fatalf("first inventory page: %+v", first)
			}
			second, _ := selectRestorePage(workspace, bindings, nil, "", 2, false, nil)
			if len(second.Repositories) != restorePageSize || second.Repositories[0].ID != "repo-0008" {
				t.Fatalf("second inventory page: %+v", second)
			}
			selected := []string{"repo-0001", "repo-0042"}
			search, _ := selectRestorePage(workspace, bindings, nil, "LOCAL-0042", 99, true, selected)
			if search.Total != 1 || search.Page != 1 || len(search.Repositories) != 1 || search.Repositories[0].ID != selected[1] {
				t.Fatalf("filtered inventory page: %+v", search)
			}
			empty, _ := selectRestorePage(workspace, bindings, nil, "", 1, true, nil)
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

func BenchmarkRestoreInventoryPage(b *testing.B) {
	const size = 2000
	s, _, workspace := registeredFixture(b)
	if err := s.locked(b.Context(), true, func(root *os.Root) error {
		base, err := s.load(root, true)
		if err != nil {
			return err
		}
		target := domain.Clone(base.Snapshot)
		w, _ := target.Find(workspace)
		for i := range size {
			w.Repositories = append(w.Repositories, domain.Repository{
				ID: domain.ID("repo"), DirectoryName: fmt.Sprintf("project-%04d", i),
			})
		}
		return s.commit(root, base, target)
	}); err != nil {
		b.Fatal(err)
	}
	for _, tc := range []struct {
		name, search string
		total        int
	}{
		{"all", "", size},
		{"filtered", "PROJECT-00", 100},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				page, err := s.RestoreInventory(b.Context(), workspace, tc.search, 10, false, nil)
				if err != nil || page.Total != tc.total || page.Page != 10 || len(page.Repositories) != restorePageSize {
					b.Fatalf("unexpected restore page: %+v, %v", page, err)
				}
			}
		})
	}
}

func TestRestoreInventoryKeepsPageAlignedAfterExclusions(t *testing.T) {
	parent := "group"
	w := domain.Workspace{Categories: []domain.Category{{ID: parent, Name: "Group"}}}
	var ids []string
	for i := range 12 {
		id := fmt.Sprintf("repo-%02d", i)
		w.Repositories = append(w.Repositories, domain.Repository{ID: id, DirectoryName: id, CategoryID: &parent})
		if i != 2 {
			ids = append(ids, id)
		}
	}
	omit := map[string]string{"repo-00": "device-excluded", "repo-10": "device-excluded"}
	for _, search := range []string{"", "GROUP/"} {
		page, repos := selectRestorePage(w, nil, omit, search, 99, true, ids)
		if page.Total != 9 || page.PageCount != 2 || page.Page != 2 || len(page.Repositories) != 1 || len(repos) != 1 ||
			page.Repositories[0].ID != "repo-11" || repos[0].ID != "repo-11" || page.Repositories[0].DesiredPath != "Group/repo-11" {
			t.Fatalf("search %q: page %+v, repositories %+v", search, page, repos)
		}
	}
	page, repos := selectRestorePage(w, nil, nil, "", 2, false, nil)
	if page.Total != 12 || len(repos) != 4 || len(page.Repositories) != 4 || repos[0].ID != "repo-08" || page.Repositories[0].DesiredPath != "Group/repo-08" {
		t.Fatalf("unfiltered page %+v, repositories %+v", page, repos)
	}
}
