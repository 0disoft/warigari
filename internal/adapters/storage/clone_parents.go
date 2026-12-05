package storage

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"
	"warigari/internal/adapters/fileops"
	"warigari/internal/domain"
)

func cloneCategoryPaths(w *domain.Workspace, desired map[string]string) map[string]string {
	categories := make(map[string]string, len(w.Categories))
	for _, category := range w.Categories {
		categories[desired[category.ID]] = category.ID
	}
	return categories
}

func verifiedCloneCategory(b *domain.Binding, folder, identity string) bool {
	return b != nil && b.Kind == "category" && !b.Orphaned && b.ActualPath == folder &&
		b.DirectoryIdentity != nil && *b.DirectoryIdentity == domain.Digest([]byte(identity))
}

func inspectCloneTarget(root *os.Root, local *domain.LocalWorkspace, categories map[string]string, rootIdentity string, existing *domain.Binding, destination string, clonable bool) (string, []string, *domain.Diagnostic) {
	if !clonable {
		return "", nil, gitProblem(domain.Fail("GIT_STRUCTURE_UNSUPPORTED", "Local-only repositories cannot be cloned."))
	}
	if existing != nil {
		return "", nil, gitProblem(domain.Fail("PATH_CONFLICT", "An existing binding must be inspected or explicitly removed before cloning."))
	}
	if _, err := root.Lstat(filepath.FromSlash(destination)); !errors.Is(err, os.ErrNotExist) {
		return "", nil, gitProblem(domain.Fail("PATH_CONFLICT", "The clone destination is occupied or inaccessible."))
	}
	return planCloneParents(root, local, categories, path.Dir(destination), rootIdentity)
}

func planCloneParents(root *os.Root, local *domain.LocalWorkspace, categories map[string]string, folder, rootIdentity string) (string, []string, *domain.Diagnostic) {
	var missing []string
	var blocked *domain.Diagnostic
	for ; folder != "."; folder = path.Dir(folder) {
		id, ok := categories[folder]
		if !ok {
			return "", nil, gitProblem(domain.Fail("BINDING_AMBIGUOUS", "The clone parent does not match a catalog category."))
		}
		if b := binding(local, id); b != nil {
			identity, err := fileops.ID(root, folder)
			if err == nil && verifiedCloneCategory(b, folder, identity) {
				if blocked != nil {
					return "", nil, blocked
				}
				slices.Reverse(missing)
				return identity, missing, nil
			}
			blocked = &domain.Diagnostic{Code: "BINDING_AMBIGUOUS", Message: "Verify or place the existing clone parent category at its catalog path first.", EntityID: id}
			continue
		}
		if _, err := root.Lstat(filepath.FromSlash(folder)); !errors.Is(err, os.ErrNotExist) {
			blocked = &domain.Diagnostic{Code: "PATH_CONFLICT", Message: "An unverified clone parent path is occupied or unavailable. Verify it before cloning.", EntityID: id}
		} else {
			missing = append(missing, folder)
		}
	}
	if blocked != nil {
		return "", nil, blocked
	}
	slices.Reverse(missing)
	return rootIdentity, missing, nil
}

func validCloneParents(p GitPlan, local *domain.LocalWorkspace, categories map[string]string, t GitTarget) bool {
	if len(t.CreateParents) == 0 {
		return true
	}
	folder := path.Dir(t.Path)
	for i := len(t.CreateParents) - 1; i >= 0; i-- {
		id, ok := categories[folder]
		if folder != t.CreateParents[i] || !ok || binding(local, id) != nil {
			return false
		}
		folder = path.Dir(folder)
	}
	if folder == "." {
		return t.ParentIdentity == p.RootIdentity
	}
	return verifiedCloneCategory(binding(local, categories[folder]), folder, t.ParentIdentity)
}

// Another clone can place a shared prefix while this item is staging its repository.
func recheckCloneParents(root *os.Root, local *domain.LocalWorkspace, categories map[string]string, t GitTarget) (string, []string, error) {
	parent := path.Dir(t.Path)
	if len(t.CreateParents) > 0 {
		parent = path.Dir(t.CreateParents[0])
	}
	identity, err := fileops.ID(root, parent)
	if err != nil || identity != t.ParentIdentity {
		return "", nil, domain.Fail("PLAN_STALE", "The reviewed clone parent directory changed.")
	}
	firstMissing := len(t.CreateParents)
	for i, folder := range t.CreateParents {
		category, ok := categories[folder]
		if !ok {
			return "", nil, domain.Fail("PLAN_STALE", "A planned clone parent no longer matches a catalog category.")
		}
		if b := binding(local, category); b != nil {
			actual, err := fileops.ID(root, folder)
			if firstMissing != len(t.CreateParents) || err != nil || !verifiedCloneCategory(b, folder, actual) {
				return "", nil, domain.Fail("PLAN_STALE", "A planned clone parent category changed during cloning.")
			}
			identity = actual
			continue
		}
		if _, err := root.Lstat(filepath.FromSlash(folder)); !errors.Is(err, os.ErrNotExist) {
			return "", nil, domain.Fail("PATH_CONFLICT", "A planned clone parent path became occupied or unavailable.")
		}
		if firstMissing == len(t.CreateParents) {
			firstMissing = i
		}
	}
	return identity, t.CreateParents[firstMissing:], nil
}

// A concurrent clone can create a prefix of the reviewed paths first.
func cloneParentSuffix(t GitTarget, identities []string) []string {
	return t.CreateParents[len(t.CreateParents)-len(identities):]
}

func wrappedClonePath(stage, first, destination string) string {
	return stage + "-parents" + destination[len(first):]
}

func moveStagedClone(root *os.Root, from, to, identity, parentIdentity string) error {
	fromParent := path.Dir(from)
	id, err := fileops.ID(root, fromParent)
	if err != nil {
		return err
	}
	return fileops.Move(root, from, to, identity, map[string]string{fromParent: id, path.Dir(to): parentIdentity})
}

func (s *Store) publishClone(ctx context.Context, data, root *os.Root, batch GitBatch, index int, item *GitItem, local *domain.LocalWorkspace, categories map[string]string, stage string) error {
	t := batch.Plan.Targets[index]
	parentIdentity, missing, err := recheckCloneParents(root, local, categories, t)
	if err != nil {
		return err
	}
	if len(missing) == 0 {
		return moveStagedClone(root, stage, t.Path, item.StageIdentity, parentIdentity)
	}

	// Stage the new directories around the finished clone. One no-replace rename
	// publishes the whole missing suffix, even when several folders are needed.
	first := missing[0]
	identities := make([]string, 0, len(missing))
	for _, folder := range missing {
		staged := wrappedClonePath(stage, first, folder)
		if err := root.Mkdir(filepath.FromSlash(staged), 0755); err != nil {
			return err
		}
		identity, err := fileops.ID(root, staged)
		if err != nil {
			return err
		}
		identities = append(identities, identity)
	}
	batch.Items[index].ParentStageIdentities = identities
	if err := s.saveGit(data, batch); err != nil {
		return err
	}
	item.ParentStageIdentities = identities
	if ctx.Err() != nil {
		return domain.Fail("CANCELLED", "The clone was cancelled before placement. The staged files were preserved.")
	}
	wrapped := wrappedClonePath(stage, first, t.Path)
	if err := moveStagedClone(root, stage, wrapped, item.StageIdentity, identities[len(identities)-1]); err != nil {
		return err
	}
	if err := moveStagedClone(root, stage+"-parents", first, identities[0], parentIdentity); err != nil {
		return err
	}
	return verifyPublishedCloneParents(root, t, identities)
}

func verifyPublishedCloneParents(root *os.Root, t GitTarget, identities []string) error {
	for i, folder := range cloneParentSuffix(t, identities) {
		if id, err := fileops.ID(root, folder); err != nil || id != identities[i] {
			return domain.Fail("PLAN_STALE", "A published clone parent no longer matches its recorded directory.")
		}
	}
	return nil
}

func bindCloneParents(local *domain.LocalWorkspace, categories map[string]string, t GitTarget, identities []string, revision string) error {
	for i, folder := range cloneParentSuffix(t, identities) {
		id, ok := categories[folder]
		if !ok || binding(local, id) != nil {
			return domain.Fail("BINDING_AMBIGUOUS", "The recorded clone parent cannot be bound to its catalog category.")
		}
		hash := domain.Digest([]byte(identities[i]))
		local.Bindings = append(local.Bindings, domain.Binding{
			EntityID: id, Kind: "category", ActualPath: folder, DirectoryIdentity: &hash, AppliedRevision: &revision,
		})
	}
	return nil
}
