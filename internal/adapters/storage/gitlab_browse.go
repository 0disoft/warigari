package storage

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"time"

	"warigari/internal/adapters/gitremote"
	"warigari/internal/domain"
)

type GitLabPlacementMatch struct {
	Repository ProjectRepository  `json:"repository"`
	Problem    *domain.Diagnostic `json:"problem,omitempty"`
}

type GitLabPlacementMatches struct {
	Project string                 `json:"project"`
	Matches []GitLabPlacementMatch `json:"matches"`
}

type GitLabAccess struct {
	Project    string `json:"project"`
	Transport  string `json:"transport"`
	State      string `json:"state"`
	ObservedAt string `json:"observedAt"`
}

func (s *Store) BrowseGitLab(ctx context.Context, command, workspace string, args map[string]any) (any, error) {
	client := s.gitClient()
	account, project, search := argString(args, "account"), strings.ToLower(argString(args, "project")), argString(args, "search")
	page := 1
	if args["page"] != nil {
		raw, _ := json.Marshal(args["page"])
		if err := json.Unmarshal(raw, &page); err != nil {
			return nil, domain.Fail("INVALID_ARGUMENT", "Use a valid GitLab listing page.")
		}
	}
	switch command {
	case "gitlab.account":
		login, err := client.GitLabAccount(ctx)
		return map[string]string{"account": login}, err
	case "gitlab.projects":
		return client.GitLabProjects(ctx, account, search, page)
	case "gitlab.branches":
		return client.GitLabBranches(ctx, account, project, search, page)
	}
	if !gitremote.GitLabProject(project) {
		return nil, domain.Fail("INVALID_ARGUMENT", "Use a GitLab.com namespace/project path.")
	}
	if command == "gitlab.access" {
		transport := argString(args, "transport")
		if transport == "" {
			transport = "https"
		}
		state := s.probeRemote(ctx, gitremote.Project(nil, project), transport)
		if ctx.Err() != nil {
			return nil, domain.Fail("CANCELLED", "The Git transport check was cancelled.")
		}
		return GitLabAccess{project, transport, state, time.Now().UTC().Format(time.RFC3339Nano)}, nil
	}
	return s.gitLabPlacementMatches(ctx, workspace, project)
}

func (s *Store) gitLabPlacementMatches(ctx context.Context, workspaceID, project string) (GitLabPlacementMatches, error) {
	result := GitLabPlacementMatches{Project: project, Matches: []GitLabPlacementMatch{}}
	err := s.locked(ctx, false, func(root *os.Root) error {
		view, err := s.loadBase(root, false)
		if err != nil {
			return err
		}
		workspace, local := view.Snapshot.Find(workspaceID)
		if workspace == nil || local == nil {
			return domain.Fail("RESOURCE_NOT_FOUND", "Select a workspace with a local folder.")
		}
		paths, bindings := domain.WorkspacePaths(*workspace), bindingsByID(local)
		for _, repo := range workspace.Repositories {
			if err := ctx.Err(); err != nil {
				return err
			}
			if repo.GitHub != nil || (repo.Source != nil && repo.Source.Origin != nil &&
				(repo.Source.Origin.Provider != "gitlab" || repo.Source.Origin.Project != project)) {
				continue
			}
			source, err := repositorySource(root, repo)
			var problem *domain.Diagnostic
			if err != nil {
				problem = gitProblem(err)
				if problem.Code != "PLAN_BLOCKED" {
					return err
				}
			}
			if gitLabProject(source.Origin) != project {
				continue
			}
			placement := recordedProjectPlacement(repo.ID, paths[repo.ID], bindings[repo.ID], local)
			row := ProjectRepository{placement, repo.DirectoryName, repo.CategoryID, nil, repo.Tags, repo.Description}
			result.Matches = append(result.Matches, GitLabPlacementMatch{row, problem})
		}
		return nil
	})
	return result, err
}
