package storage

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"warigari/internal/domain"
)

func (s *Store) prepareCategoryBatch(ctx context.Context, root *os.Root, draft *FileDraft, workspace *domain.Workspace, local, target *domain.LocalWorkspace, desired map[string]string, selected []string) error {
	categories := cloneCategoryPaths(workspace, desired)
	bindings := bindingsByID(local)
	create := make(map[string]string)
	checked := make(map[string]bool)
	for _, id := range selected {
		folder := desired[id]
		if categories[folder] != id || folder == "" {
			return domain.Fail("RESOURCE_NOT_FOUND", "A selected category was not found in this workspace.")
		}
		for ; folder != "." && !checked[folder]; folder = path.Dir(folder) {
			if err := ctx.Err(); err != nil {
				return domain.Fail("CANCELLED", "Folder preparation was cancelled.")
			}
			checked[folder] = true
			category := categories[folder]
			if category == "" {
				return domain.Fail("BINDING_AMBIGUOUS", "A folder parent is not a catalog category.")
			}
			if existing := bindings[category]; existing != nil {
				if err := verifyPlacementParent(ctx, root, workspace, local, folder, desired); err != nil {
					return domain.Fail("BINDING_AMBIGUOUS", "Review the existing binding for "+folder+" before preparing folders.")
				}
				if err := s.parentGuard(root, draft, folder); err != nil {
					return err
				}
				break
			}
			if _, err := root.Lstat(filepath.FromSlash(folder)); !errors.Is(err, os.ErrNotExist) {
				return domain.Fail("PATH_CONFLICT", "Review the existing or inaccessible folder "+folder+" separately.")
			}
			create[folder] = category
		}
	}
	paths := make([]string, 0, len(create))
	for folder := range create {
		paths = append(paths, folder)
	}
	slices.SortFunc(paths, func(a, b string) int {
		if depth := strings.Count(a, "/") - strings.Count(b, "/"); depth != 0 {
			return depth
		}
		return strings.Compare(a, b)
	})
	for _, folder := range paths {
		id := create[folder]
		draft.Steps = append(draft.Steps, FileStep{Kind: "mkdir", EntityID: id, To: folder})
		target.Bindings = append(target.Bindings, domain.Binding{EntityID: id, Kind: "category", ActualPath: folder})
	}
	return nil
}
