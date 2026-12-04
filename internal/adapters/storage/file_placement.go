package storage

import (
	"context"
	"os"
	"path"
	"strings"
	"warigari/internal/adapters/discovery"
	"warigari/internal/adapters/fileops"
	"warigari/internal/domain"
)

func verifyPlacementParent(ctx context.Context, root *os.Root, workspace *domain.Workspace, local *domain.LocalWorkspace, parent string, paths map[string]string) error {
	for _, category := range workspace.Categories {
		if paths[category.ID] != parent {
			continue
		}
		b := binding(local, category.ID)
		identity, err := fileops.ID(root, parent)
		observed, observeErr := discovery.Observe(ctx, root, parent)
		if b == nil || b.Orphaned || b.ActualPath != parent || b.DirectoryIdentity == nil || err != nil ||
			*b.DirectoryIdentity != domain.Digest([]byte(identity)) || observeErr != nil || observed.Kind != "category" {
			return domain.Fail("BINDING_AMBIGUOUS", "The destination parent needs its verified desired category binding.")
		}
		return nil
	}
	return domain.Fail("RESOURCE_NOT_FOUND", "The destination parent is not a registered category.")
}

func (s *Store) preparePlacementSteps(ctx context.Context, root *os.Root, draft *FileDraft, local *domain.LocalWorkspace, kind, source, destination string) error {
	selected := draft.SelectedID
	switch kind {
	case "mkdir":
		if err := s.destination(root, draft, destination, ""); err != nil {
			return err
		}
		if draft.Adopt {
			observed, err := discovery.Observe(ctx, root, destination)
			if err != nil || observed.Kind != "category" {
				return domain.Fail("BINDING_AMBIGUOUS", "Only an existing ordinary directory can be explicitly adopted as a category.")
			}
			observation, err := fileops.Inspect(ctx, root, destination)
			if err != nil {
				return err
			}
			draft.Checks = append(draft.Checks, FileCheck{destination, observation.Identity, observation.Evidence})
		} else {
			draft.Steps = append(draft.Steps, FileStep{Kind: "mkdir", EntityID: selected, To: destination})
		}
		if binding(local, selected) == nil {
			local.Bindings = append(local.Bindings, domain.Binding{EntityID: selected, Kind: "category", ActualPath: destination})
		}
	case "bind":
		observation, err := fileops.InspectBinding(ctx, root, source)
		if err != nil {
			return err
		}
		draft.Checks = append(draft.Checks, FileCheck{source, observation.Identity, observation.Evidence})
		return s.parentGuard(root, draft, path.Dir(source))
	default:
		step, err := s.observeMove(ctx, root, draft, selected, source, destination, kind, true)
		if err != nil {
			return err
		}
		if source != destination {
			if domain.Fold(source) == domain.Fold(destination) {
				stage := ".warigari/staging/" + draft.OperationID + "/" + selected
				first := step
				first.Kind = "stage"
				first.To = stage
				draft.Steps = append(draft.Steps, first)
				step.From = stage
			}
			draft.Steps = append(draft.Steps, step)
		}
		for i := range local.Bindings {
			b := &local.Bindings[i]
			if under(b.ActualPath, source) {
				b.ActualPath = destination + strings.TrimPrefix(b.ActualPath, source)
			}
		}
	}
	return nil
}
