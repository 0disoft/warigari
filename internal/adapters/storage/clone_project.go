package storage

import (
	"context"
	"os"
	"strings"

	"warigari/internal/adapters/gitremote"
	"warigari/internal/domain"
)

func newCloneProject(args map[string]any) (*domain.ProjectRemote, error) {
	github, gitlab := argString(args, "github"), argString(args, "gitlab")
	if github != "" && gitlab != "" {
		return nil, domain.Fail("INVALID_ARGUMENT", "Select one clone provider.")
	}
	if github != "" {
		if project := gitremote.ParseKey("github.com/" + github); project != nil {
			return project, nil
		}
		return nil, domain.Fail("INVALID_ARGUMENT", "Use a canonical GitHub owner/repository identity.")
	}
	if gitlab != "" {
		if project := gitremote.ParseKey("gitlab.com/" + gitlab); project != nil {
			return project, nil
		}
		return nil, domain.Fail("INVALID_ARGUMENT", "Use a GitLab.com namespace/project path.")
	}
	return nil, nil
}

// Catalog v2 carries the origin in the draft. The legacy target envelope only
// contains the placement projection, including when recovered from a journal.
func cloneDraftRepository(plan GitPlan, target GitTarget) domain.Repository {
	workspace, _ := plan.Draft.Find(plan.Plan.WorkspaceID)
	return *editRepo(workspace, target.Repository.ID)
}

func checkRegisteredCloneSource(data *os.Root, workspace *domain.Workspace, plan GitPlan, target GitTarget) error {
	expected := argString(plan.Arguments, "expectedRemote")
	if argString(plan.Arguments, "checkoutRevision") == "" && expected == "" {
		return nil
	}
	if workspace == nil {
		return domain.Fail("PLAN_STALE", "The workspace changed during cloning.")
	}
	latest := editRepo(workspace, target.Repository.ID)
	if latest == nil || domain.Hash(latest) != domain.Hash(target.Repository) || !restoreCloneSourceMatches(latest, plan.Arguments) {
		return domain.Fail("PLAN_STALE", "The repository changed during cloning.")
	}
	source, err := repositorySource(data, *latest)
	if err != nil || gitLabProject(source.Origin) != target.GitLab ||
		(expected != "" && gitremote.ProjectKey(source.Origin) != expected) {
		return domain.Fail("PLAN_STALE", "The registered remote changed during cloning.")
	}
	return nil
}

func (s *Store) verifyCloneBranch(ctx context.Context, directory, branch string) error {
	if branch == "" {
		return nil
	}
	actual, err := s.gitClient().Git(ctx, directory, "symbolic-ref", "--quiet", "HEAD")
	if ctx.Err() != nil {
		return domain.Fail("CANCELLED", "The selected clone branch could not be checked before cancellation.")
	}
	if err != nil || string(actual) != "refs/heads/"+branch {
		return domain.Fail("BINDING_AMBIGUOUS", "The checkout is not on the selected branch. Its files were preserved.")
	}
	return nil
}

func saveCloneGitLabMapping(data *os.Root, plan GitPlan, target GitTarget, catalogVersion int) error {
	if catalogVersion == 2 || argString(plan.Arguments, "gitlab") == "" {
		return nil
	}
	mapping, err := readGitLabMapping(data, target.Repository.ID)
	if err != nil || mapping.Project == target.GitLab {
		return err
	}
	if mapping.Project != "" {
		return domain.Fail("PLAN_STALE", "A different mapping already exists for the new clone.")
	}
	mapping.Project = target.GitLab
	return writeGitLabMapping(data, mapping)
}

func cloneProjectName(project *domain.ProjectRemote) string {
	return project.Project[strings.LastIndexByte(project.Project, '/')+1:]
}
