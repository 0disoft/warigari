package application

import (
	"context"
	"slices"

	"warigari/internal/adapters/storage"
)

type BundleExportOptions struct {
	Transport   string   `json:"transport,omitempty"`
	WorkspaceID string   `json:"workspaceId"`
	CategoryID  string   `json:"categoryId,omitempty"`
	Pins        []string `json:"repositoryIds,omitempty"`
	Mappings    []string `json:"gitLabRepositoryIds,omitempty"`
}

func (s *Service) ExportWorkspaceBundle(ctx context.Context, id string, options BundleExportOptions) Result {
	if options.WorkspaceID == "" || len(options.Pins) > 128 || len(options.Mappings) > 128 ||
		(options.Transport != "" && options.Transport != "https" && options.Transport != "ssh") {
		return Failure(id, "INVALID_ARGUMENT", "Select a workspace, up to 128 pins and mappings, and HTTPS or SSH.")
	}
	store, err := s.stateStore()
	if err != nil {
		return failResult(id, err)
	}
	bundle, err := store.ExportWorkspaceBundle(ctx, options.WorkspaceID, options.CategoryID, options.Pins, options.Mappings, options.Transport)
	if err != nil {
		return failResult(id, err)
	}
	return Success(id, bundle)
}

func (s *Service) ImportWorkspaceBundle(ctx context.Context, id string, raw []byte, phase, expected string, approved []string, includeHeads bool) Result {
	if (includeHeads && phase != "checkout-overview") || !slices.Contains([]string{"structure", "mappings", "checkouts", "checkout-overview"}, phase) ||
		(expected != "" && (!sha256Revision.MatchString(expected) || phase == "checkouts" || phase == "checkout-overview")) ||
		(len(approved) != 0 && (phase != "mappings" || expected == "" || len(approved) > 128)) ||
		(phase == "mappings" && expected != "" && len(approved) == 0) {
		return Failure(id, "INVALID_ARGUMENT", "Review a bundle stage first and explicitly select any mappings to apply.")
	}
	store, err := s.stateStore()
	if err != nil {
		return failResult(id, err)
	}
	result, err := store.ImportWorkspaceBundle(ctx, raw, phase, expected, approved)
	if err != nil {
		return failResult(id, err)
	}
	reply := Success(id, result)
	switch result := result.(type) {
	case storage.RestoreOverview:
		projectCheckoutHeads(result, includeHeads)
	case storage.WorkspaceBundleReview:
		if !result.Applied {
			reply.Status = "planned"
		}
	case storage.GitLabTransferReview:
		if len(result.Applied) == 0 {
			reply.Status = "planned"
		}
	}
	return reply
}
