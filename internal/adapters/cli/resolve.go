package cli

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"warigari/internal/application"
	"warigari/internal/domain"

	"github.com/spf13/cobra"
)

type workspaceListingData struct {
	ActiveWorkspaceID *string `json:"activeWorkspaceId"`
	Workspaces        []struct {
		ID   string `json:"id"`
		Name string `json:"name"`
		Root string `json:"root"`
	} `json:"workspaces"`
}

func loadWorkspaceListing(ctx context.Context, app *application.Service) (workspaceListingData, error) {
	result := app.Dispatch(ctx, application.Request{
		APIVersion: application.APIVersion,
		RequestID:  application.ID("req"),
		Command:    "workspace.list",
		Mode:       "execute",
		Arguments:  map[string]any{},
	})
	if !result.OK && len(result.Errors) > 0 {
		return workspaceListingData{}, domain.Fail(result.Errors[0].Code, result.Errors[0].Message)
	}
	raw, err := json.Marshal(result.Data)
	if err != nil {
		return workspaceListingData{}, err
	}
	var listing workspaceListingData
	err = json.Unmarshal(raw, &listing)
	return listing, err
}

func isWithinDirectory(candidate, root string) bool {
	if candidate == "" || root == "" {
		return false
	}
	cleanCandidate := filepath.Clean(candidate)
	cleanRoot := filepath.Clean(root)
	if runtime.GOOS == "windows" {
		cleanCandidate = strings.ToLower(cleanCandidate)
		cleanRoot = strings.ToLower(cleanRoot)
	}
	if cleanCandidate == cleanRoot {
		return true
	}
	rel, err := filepath.Rel(cleanRoot, cleanCandidate)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func resolveWorkspaceID(ctx context.Context, app *application.Service, specified string, interactive bool) (string, error) {
	missing := domain.Fail("INVALID_ARGUMENT", "Specify a workspace with --workspace ws_<uuid> (see `wrgr workspace list`).")
	if !interactive {
		if specified == "" {
			return "", missing
		}
		return specified, nil
	}
	listing, err := loadWorkspaceListing(ctx, app)
	if err != nil {
		return "", err
	}
	lookup := func(value string) (string, error) {
		var match string
		for _, ws := range listing.Workspaces {
			if ws.ID == value {
				return ws.ID, nil
			}
		}
		for _, ws := range listing.Workspaces {
			if !strings.EqualFold(ws.Name, value) {
				continue
			}
			if match != "" {
				return "", domain.Fail("INVALID_ARGUMENT", "Multiple workspaces have that name. Select an explicit ID from `wrgr workspace list`.")
			}
			match = ws.ID
		}
		if match == "" {
			return "", domain.Fail("RESOURCE_NOT_FOUND", "The selected workspace was not found. List IDs and names with `wrgr workspace list`.")
		}
		return match, nil
	}
	if value := strings.TrimSpace(specified); value != "" {
		return lookup(value)
	}
	if value := strings.TrimSpace(app.Env("WARIGARI_WORKSPACE")); value != "" {
		return lookup(value)
	}
	if cwd, err := os.Getwd(); err == nil {
		if canonical, err := filepath.EvalSymlinks(cwd); err == nil {
			cwd = canonical
		}
		bestID, bestLen := "", 0
		for _, ws := range listing.Workspaces {
			if ws.Root != "" && isWithinDirectory(cwd, ws.Root) && len(ws.Root) > bestLen {
				bestID, bestLen = ws.ID, len(ws.Root)
			}
		}
		if bestID != "" {
			return bestID, nil
		}
	}
	if listing.ActiveWorkspaceID != nil && *listing.ActiveWorkspaceID != "" {
		return *listing.ActiveWorkspaceID, nil
	}
	if len(listing.Workspaces) == 1 {
		return listing.Workspaces[0].ID, nil
	}
	return "", missing
}

func normalizeInteractiveRoot(root string, interactive bool) string {
	if !interactive || root == "" || filepath.IsAbs(root) {
		return root
	}
	if abs, err := filepath.Abs(root); err == nil {
		return abs
	}
	return root
}

func workspaceCompletionFunc(app *application.Service) func(*cobra.Command, []string, string) ([]string, cobra.ShellCompDirective) {
	return func(cmd *cobra.Command, _ []string, toComplete string) ([]string, cobra.ShellCompDirective) {
		listing, err := loadWorkspaceListing(cmd.Context(), app)
		if err != nil {
			return nil, cobra.ShellCompDirectiveNoFileComp
		}
		prefix := strings.ToLower(toComplete)
		suggestions := make([]string, 0, len(listing.Workspaces))
		for _, ws := range listing.Workspaces {
			if prefix == "" || strings.HasPrefix(strings.ToLower(ws.ID), prefix) || strings.HasPrefix(strings.ToLower(ws.Name), prefix) {
				desc := ws.Name
				if ws.Root != "" {
					desc += " (" + ws.Root + ")"
				}
				suggestions = append(suggestions, ws.ID+"\t"+desc)
			}
		}
		return suggestions, cobra.ShellCompDirectiveNoFileComp
	}
}
