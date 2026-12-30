package storage

import (
	"context"
	"os"
	"slices"
	"time"

	"warigari/internal/adapters/discovery"
	"warigari/internal/adapters/fileops"
	"warigari/internal/adapters/gitremote"
	"warigari/internal/domain"
)

type SavedRestoreCheckout struct {
	Path              string  `json:"relativePath"`
	DirectoryIdentity string  `json:"directoryIdentity"`
	Branch            *string `json:"branch"`
	Dirty             *bool   `json:"dirty"`
	head              string
}

type SavedRestoreReviewRow struct {
	RestoreSelectionEntry
	Action         string             `json:"action"`
	Reason         string             `json:"reason,omitempty"`
	CheckoutGroup  string             `json:"checkoutGroup,omitempty"`
	Problem        *domain.Diagnostic `json:"problem,omitempty"`
	remote         string
	boundCandidate *discovery.Candidate
	boundCheckout  *SavedRestoreCheckout
}

type SavedRestoreReview struct {
	WorkspaceID       string                            `json:"workspaceId"`
	SelectionRevision string                            `json:"selectionRevision"`
	CatalogRevision   string                            `json:"catalogRevision"`
	LocalRevision     string                            `json:"localStateRevision"`
	ScanComplete      *bool                             `json:"scanComplete"`
	Projects          []SavedRestoreReviewRow           `json:"projects"`
	Checkouts         map[string][]SavedRestoreCheckout `json:"checkouts"`
	CloneGroups       [][]string                        `json:"cloneGroups"`
}

func (s *Store) loadRestoreReview(ctx context.Context, workspaceID, expected string) (View, savedRestoreSelection, error) {
	var view View
	var saved savedRestoreSelection
	err := s.locked(ctx, false, func(data *os.Root) error {
		var err error
		view, err = s.loadBase(data, false)
		if err != nil {
			return err
		}
		if workspace, local := view.Snapshot.Find(workspaceID); workspace == nil || local == nil {
			return domain.Fail("RESOURCE_NOT_FOUND", "Select a workspace with a local folder.")
		}
		if expected == "" {
			return nil
		}
		var revision string
		saved, revision, err = readRestoreSelection(data, view.Snapshot, workspaceID)
		if err != nil {
			return err
		}
		if revision != expected {
			return domain.Fail("PLAN_STALE", "The saved restore selection changed. Reload it before reviewing.")
		}
		return nil
	})
	return view, saved, err
}

// ReviewSavedRestore inspects one saved selection without creating plans or changing project files.
func (s *Store) ReviewSavedRestore(ctx context.Context, workspaceID, expected string) (SavedRestoreReview, error) {
	return s.ReviewRestore(ctx, workspaceID, expected, nil)
}

// ReviewRestore inspects a reviewed saved selection or explicit project IDs.
func (s *Store) ReviewRestore(ctx context.Context, workspaceID, expected string, ids []string) (SavedRestoreReview, error) {
	return s.reviewRestore(ctx, workspaceID, expected, ids, false)
}

func (s *Store) reviewRestore(ctx context.Context, workspaceID, expected string, ids []string, preferredOnly bool) (SavedRestoreReview, error) {
	result := SavedRestoreReview{
		WorkspaceID: workspaceID, SelectionRevision: expected, Projects: []SavedRestoreReviewRow{},
		Checkouts: map[string][]SavedRestoreCheckout{}, CloneGroups: [][]string{},
	}
	if (expected != "") == (len(ids) != 0) {
		return result, domain.Fail("INVALID_ARGUMENT", "Choose a saved selection revision or explicit repository IDs.")
	}
	view, saved, err := s.loadRestoreReview(ctx, workspaceID, expected)
	if err != nil {
		return result, err
	}
	w, local := view.Snapshot.Find(workspaceID)
	result.CatalogRevision, result.LocalRevision = view.Snapshot.CatalogRevision(), view.Snapshot.Local.Revision
	canonical, evidence, err := VerifyRoot(local.Root, s.Directory, nil)
	if err != nil {
		return result, err
	}
	if expected == "" {
		repos := make(map[string]domain.Repository, len(w.Repositories))
		for _, repo := range w.Repositories {
			repos[repo.ID] = repo
		}
		saved.Projects, err = selectRestoreProjects(nil, repos, domain.WorkspacePaths(*w), ids)
		if err != nil {
			return result, err
		}
	}
	policy, err := s.policy(view)
	if err != nil {
		return result, err
	}
	omit := policy.omitted(w, local)
	for _, item := range saved.Projects {
		if omit[item.ID] != "" {
			return result, excludedError()
		}
	}
	data, err := os.OpenRoot(s.Directory)
	if err != nil {
		return result, err
	}
	defer data.Close()
	localRemotes := map[string]struct {
		repo   domain.Repository
		gitlab string
	}{}
	result, err = s.inspectRestoreLayout(ctx, result, w, local, saved.Projects, canonical, evidence, preferredOnly,
		func(repo domain.Repository) (domain.RepositorySource, error) {
			source, err := repositorySource(data, repo)
			if err == nil && repo.GitHub == nil {
				localRemotes[repo.ID] = struct {
					repo   domain.Repository
					gitlab string
				}{repo, gitLabProject(source.Origin)}
			}
			return source, err
		})
	if err != nil {
		return result, err
	}
	current, _, err := s.loadRestoreReview(ctx, workspaceID, expected)
	if err != nil {
		return result, err
	}
	latest, err := s.policy(current)
	if err != nil {
		return result, err
	}
	if latest.Revision != policy.Revision {
		return result, policyChanged()
	}
	_, observed, err := VerifyRoot(local.Root, s.Directory, nil)
	if err != nil || evidence != observed ||
		result.LocalRevision != current.Snapshot.Local.Revision ||
		result.CatalogRevision != current.Snapshot.CatalogRevision() {
		return result, domain.Fail("PLAN_STALE", "The workspace changed during restore review. Review the selection again.")
	}
	for _, previous := range localRemotes {
		remote, err := gitLabForRepository(data, previous.repo)
		if err != nil {
			return result, err
		}
		if remote != previous.gitlab {
			return result, domain.Fail("PLAN_STALE", "A local remote mapping changed during restore review. Review the selection again.")
		}
	}
	return result, nil
}

func (s *Store) inspectRestoreLayout(ctx context.Context, result SavedRestoreReview, w *domain.Workspace, local *domain.LocalWorkspace,
	projects []savedRestoreProject, canonical, evidence string, preferredOnly bool,
	resolve func(domain.Repository) (domain.RepositorySource, error)) (SavedRestoreReview, error) {
	root, err := os.OpenRoot(canonical)
	if err != nil {
		return result, err
	}
	defer root.Close()
	rootID, err := fileops.ID(root, ".")
	if err != nil || domain.Digest([]byte(rootID)) != evidence {
		return result, domain.Fail("PLAN_STALE", "The root directory changed while preparing restore.")
	}
	paths := domain.WorkspacePaths(*w)
	bindings := bindingsByID(local)
	repos := make(map[string]domain.Repository, len(w.Repositories))
	for _, repo := range w.Repositories {
		repos[repo.ID] = repo
	}
	wanted := map[string]GitTarget{}
	var preferred []string
	for _, entry := range s.describeRestoreProjects(ctx, projects, local, repos, paths, nil, false) {
		row := SavedRestoreReviewRow{RestoreSelectionEntry: entry, Action: "attention"}
		if entry.State == "missing" {
			row.Reason = "missing"
		} else {
			repo, b := repos[entry.ID], bindings[entry.ID]
			source, err := resolve(repo)
			if err != nil {
				if problem := gitProblem(err); problem.Code == "PLAN_BLOCKED" {
					row.Reason, row.Problem = "conflict", problem
					row.remote = gitremote.ProjectKey(source.Origin)
					result.Projects = append(result.Projects, row)
					continue
				}
				return result, err
			}
			gitlab := gitLabProject(source.Origin)
			key := gitremote.ProjectKey(source.Origin)
			row.remote = key
			candidate, verified := observeBoundCheckout(ctx, root, b, repo, gitlab, &s.restoreGitConfig)
			row.State = savedProjectState(root, true, b, entry.DesiredPath, key != "", verified)
			row.Reason = row.State
			switch {
			case verified:
				row.Action, row.Reason = "connected", ""
				row.boundCandidate = &candidate
				if include, _ := ctx.Value(placementEvidenceKey{}).(bool); include {
					checkout := s.inspectRestoreCheckout(ctx, root, candidate, GitTarget{Repository: repo, GitLab: gitlab})
					row.boundCheckout = &checkout
				}
			case key != "":
				row.CheckoutGroup = key
				wanted[key] = GitTarget{Repository: repo, GitLab: gitlab}
				preferred = append(preferred, row.DesiredPath)
				if preferredOnly && row.PreviousPath != "" && row.PreviousPath != row.DesiredPath {
					preferred = append(preferred, row.PreviousPath)
				}
				if b != nil && b.ActualPath != row.DesiredPath {
					preferred = append(preferred, b.ActualPath)
				}
			}
		}
		result.Projects = append(result.Projects, row)
	}
	var clones []string
	if len(wanted) != 0 {
		var candidates []discovery.Candidate
		complete := false
		if preferredOnly {
			candidates, _, err = discovery.PreferredRestoreCheckouts(ctx, root, *w, *local, preferred, &s.restoreGitConfig)
		} else {
			var report discovery.Report
			report, err = discovery.ScanRestore(ctx, canonical, *w, *local, preferred, &s.restoreGitConfig)
			candidates, complete = report.Candidates, report.Complete
		}
		if err != nil {
			return result, err
		}
		result.ScanComplete = &complete
		result.Checkouts = s.savedRestoreCheckouts(ctx, root, candidates, wanted)
		categories := cloneCategoryPaths(w, paths)
		for i := range result.Projects {
			row := &result.Projects[i]
			if row.CheckoutGroup == "" {
				continue
			}
			matches := result.Checkouts[row.CheckoutGroup]
			switch {
			case !complete && !preferredOnly:
				row.Reason = "incomplete"
			case len(matches) > 1:
				row.Reason = "ambiguous"
			case len(matches) == 1:
				row.Action, row.Reason = "existing", ""
			case preferredOnly:
				row.Reason = "incomplete"
			default:
				_, _, row.Problem = inspectCloneTarget(root, local, categories, rootID, bindings[row.ID], row.DesiredPath, true)
				if row.Problem == nil {
					row.Action, row.Reason = "clone", ""
					clones = append(clones, row.ID)
				} else {
					row.Reason = "conflict"
				}
			}
		}
	}
	if ctx.Err() != nil {
		return result, domain.Fail("CANCELLED", "The saved restore review was cancelled.")
	}
	for group := range slices.Chunk(clones, gitPlanTargetLimit) {
		result.CloneGroups = append(result.CloneGroups, group)
	}
	return result, nil
}

func (s *Store) savedRestoreCheckouts(ctx context.Context, root *os.Root, candidates []discovery.Candidate, wanted map[string]GitTarget) map[string][]SavedRestoreCheckout {
	result := map[string][]SavedRestoreCheckout{}

	for _, candidate := range candidates {
		if candidate.Kind != "repository" || candidate.ExistingID != nil ||
			candidate.DirectoryIdentity == "" {
			continue
		}
		keys := map[string]bool{}
		if candidate.Registerable {
			keys[gitremote.Key(candidate.GitHub, candidate.GitLab)] = true
		}
		for _, remote := range candidate.RemoteChoices() {
			keys[gitremote.Key(&remote.Repository, "")] = true
		}
		for _, remote := range candidate.GitLabChoices() {
			keys[gitremote.Key(nil, remote.Project)] = true
		}
		for key := range keys {
			target, selected := wanted[key]
			if !selected {
				continue
			}
			result[key] = append(result[key], s.inspectRestoreCheckout(ctx, root, candidate, target))
		}
	}
	return result
}

func (s *Store) inspectRestoreCheckout(ctx context.Context, root *os.Root, candidate discovery.Candidate, target GitTarget) SavedRestoreCheckout {
	checkout := SavedRestoreCheckout{Path: candidate.Path, DirectoryIdentity: candidate.DirectoryIdentity}
	if ctx.Err() != nil {
		return checkout
	}
	identity, err := fileops.ID(root, candidate.Path)
	if err != nil || domain.Digest([]byte(identity)) != candidate.DirectoryIdentity {
		return checkout
	}
	target.Path, target.Identity, target.Evidence = candidate.Path, identity, candidate.Evidence
	statusCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	status, _ := s.gitSafeWithConfigCache(statusCtx, root, target, &s.restoreGitConfig)
	if status.Head != "" {
		checkout.Branch, checkout.Dirty, checkout.head = status.Branch, &status.Dirty, status.Head
	}
	return checkout
}
