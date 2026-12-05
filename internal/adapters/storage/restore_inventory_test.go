package storage

import (
	"fmt"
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
