package application

import (
	"context"
	"encoding/json"

	"warigari/internal/adapters/storage"
)

func (s *Service) workspaceReadiness(ctx context.Context, r Request, store *storage.Store) Result {
	var selected struct {
		Repositories        []string `json:"repositoryIds"`
		Credentials         []string `json:"credentialNames"`
		ProjectTools        bool     `json:"projectTools"`
		ProjectToolVersions bool     `json:"projectToolVersions"`
	}
	raw, _ := json.Marshal(r.Arguments)
	if err := json.Unmarshal(raw, &selected); err != nil {
		return Failure(r.RequestID, "INVALID_ARGUMENT", "Choose repository IDs and optional credential names.")
	}
	var projectToolLookup func(string) (string, error)
	var probe storage.ToolVersionProbe
	if selected.ProjectTools || selected.ProjectToolVersions {
		projectToolLookup = s.Lookup
	}
	if selected.ProjectToolVersions {
		probe = s.projectToolVersion
	}
	report, err := store.WorkspaceReadinessWithVersions(ctx, r.WorkspaceID, selected.Repositories, selected.Credentials, s.localToolAvailability(), projectToolLookup, probe)
	if err != nil {
		return failResult(r.RequestID, err)
	}
	return Success(r.RequestID, report)
}

func workspaceRemoteAccess(ctx context.Context, r Request, store *storage.Store) Result {
	var args struct {
		Repositories []string `json:"repositoryIds"`
		Transport    string   `json:"transport"`
	}
	raw, _ := json.Marshal(r.Arguments)
	if err := json.Unmarshal(raw, &args); err != nil {
		return Failure(r.RequestID, "INVALID_ARGUMENT", "Choose repository IDs and an optional Git transport.")
	}
	report, err := store.CheckRemoteAccess(ctx, r.WorkspaceID, args.Transport, args.Repositories)
	if err != nil {
		return failResult(r.RequestID, err)
	}
	return Success(r.RequestID, report)
}

func (s *Service) localToolAvailability() map[string]string {
	tools := map[string]string{}
	for _, tool := range []string{"git", "gh", "ssh"} {
		tools[tool] = "available"
		if _, err := s.Lookup(tool); err != nil {
			tools[tool] = "missing"
		}
	}
	return tools
}
