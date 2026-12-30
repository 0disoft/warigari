package storage

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"time"
	"warigari/internal/adapters/gitclient"

	"warigari/internal/adapters/fileops"
	"warigari/internal/adapters/gitremote"
	"warigari/internal/domain"
)

type RestoreProfileRow struct {
	checkout *SavedRestoreCheckout
	distance *gitclient.CommitDistance
	domain.RestoreProfileEntry
	WorkspaceID string             `json:"workspaceId,omitempty"`
	Path        string             `json:"path,omitempty"`
	Origin      string             `json:"origin,omitempty"`
	Remote      string             `json:"remote,omitempty"`
	RootID      string             `json:"rootIdentity,omitempty"`
	DirectoryID string             `json:"directoryIdentity,omitempty"`
	Action      string             `json:"action"`
	Problem     *domain.Diagnostic `json:"problem,omitempty"`
}

type RestoreProfileReview struct {
	branches       map[string]string
	sessionProblem *domain.Diagnostic
	ProfileID      string              `json:"profileId"`
	Revision       string              `json:"revision"`
	Review         string              `json:"review"`
	Rows           []RestoreProfileRow `json:"rows"`
}

type RestoreProfileItem struct {
	RestoreProfileRow
	State  string `json:"state"`
	PlanID string `json:"planId,omitempty"`
}

type RestoreProfileRun struct {
	profileTraffic
	NetworkLimit int                  `json:"networkLimit,omitempty"`
	Version      int                  `json:"schemaVersion"`
	JobID        string               `json:"jobId"`
	ProfileID    string               `json:"profileId"`
	Revision     string               `json:"revision"`
	Items        []RestoreProfileItem `json:"items"`
}

func (s *Store) ReviewRestoreProfile(ctx context.Context, id string) (RestoreProfileReview, error) {
	return s.reviewRestoreProfile(ctx, id, false)
}

func (s *Store) reviewRestoreProfile(ctx context.Context, id string, inspectWorktree bool) (RestoreProfileReview, error) {
	var result RestoreProfileReview
	view, err := s.Load(ctx)
	if err != nil {
		return result, err
	}
	catalog := view.Snapshot.Catalog
	position := slices.IndexFunc(catalog.Profiles, func(p domain.RestoreProfile) bool { return p.ID == id })
	if position < 0 {
		return result, domain.Fail("RESOURCE_NOT_FOUND", "The restore profile was not found in the current catalog.")
	}
	revision := catalog.Profiles[position].Current()
	result = RestoreProfileReview{ProfileID: id, Revision: revision.Revision, Rows: make([]RestoreProfileRow, 0, len(revision.Entries))}
	if inspectWorktree {
		// Optional branch labels never participate in the approval digest.
		sessions, err := s.sessionsForProfiles(ctx, view, catalog.Profiles[position:position+1])
		if err != nil {
			result.sessionProblem = gitProblem(err)
		} else if len(sessions) == 1 {
			result.branches = sessions[0].Branches
		}
	}
	policy, err := s.policy(view)
	if err != nil {
		return result, err
	}
	omitted := map[string]map[string]string{}
	for _, w := range catalog.Workspaces {
		_, local := view.Snapshot.Find(w.ID)
		omitted[w.ID] = policy.omitted(&w, local)
	}
	placements := profilePlacements(catalog)
	locations := map[string]int{}
	paths := profileReviewPaths{}
	for _, pin := range revision.Entries {
		if err := ctx.Err(); err != nil {
			return result, err
		}
		if omitted[placements[pin.PlacementID].Workspace][pin.PlacementID] != "" {
			return result, excludedError()
		}
		row, location := s.inspectProfilePlacement(ctx, view, paths, placements[pin.PlacementID], pin, inspectWorktree)
		result.checkLocation(locations, location, &row)
		result.Rows = append(result.Rows, row)
	}
	current, err := s.Load(ctx)
	if err != nil {
		return result, err
	}
	if current.Digest == nil || *current.Digest != *view.Digest {
		return result, domain.Fail("PLAN_STALE", "Local metadata changed during the restore profile review.")
	}
	latest, err := s.policy(current)
	if err != nil {
		return result, err
	}
	if latest.Revision != policy.Revision {
		return result, policyChanged()
	}
	result.Review = domain.Hash([]any{policy.Revision, view.Snapshot.Local.DeviceID, *view.Digest, id, result.Revision, result.Rows})
	return result, nil
}

// Scoped to a single snapshot. Applying an item must inspect its newly loaded view.
type profileReviewPaths map[string]*profileWorkspacePaths

type profileWorkspacePaths struct {
	desired    map[string]string
	categories map[string]string
}

func (s *Store) inspectProfilePlacement(ctx context.Context, view View, paths profileReviewPaths, placement profilePlacement, pin domain.RestoreProfileEntry, inspectWorktree bool) (RestoreProfileRow, string) {
	row := RestoreProfileRow{RestoreProfileEntry: pin, WorkspaceID: placement.Workspace, Action: "conflict"}
	var location string
	conflict := func(err error) (RestoreProfileRow, string) {
		row.Problem = gitProblem(err)
		return row, location
	}
	selected, ok := profileRemote(placement, pin)
	if !ok {
		return conflict(domain.Fail("PLAN_STALE", "The placement or selected remote role no longer matches the profile."))
	}
	row.Origin, row.Remote = gitremote.ProjectKey(placement.Repo.Source.Origin), gitremote.ProjectKey(selected)
	workspace, local := view.Snapshot.Find(placement.Workspace)
	layout := paths[workspace.ID]
	if layout == nil {
		layout = &profileWorkspacePaths{desired: domain.WorkspacePaths(*workspace)}
		paths[workspace.ID] = layout
	}
	row.Path = layout.desired[pin.PlacementID]
	if local == nil || local.Root == "" {
		return conflict(domain.Fail("RESOURCE_NOT_FOUND", "Assign a local folder to this workspace before restoring."))
	}
	root, err := restoreRoot(local, s.Directory)
	if err != nil {
		return conflict(err)
	}
	defer root.Close()
	row.RootID, err = fileops.ID(root, ".")
	if err != nil {
		return conflict(err)
	}
	location = domain.Fold(filepath.Join(root.Name(), filepath.FromSlash(row.Path)))
	bound := binding(local, pin.PlacementID)
	if bound != nil && (bound.Orphaned || bound.ActualPath != row.Path) {
		return conflict(domain.Fail("BINDING_AMBIGUOUS", "This placement has a different local binding. Review that checkout first."))
	}
	data, err := os.OpenRoot(s.Directory)
	if err != nil {
		return conflict(err)
	}
	source, err := repositorySource(data, placement.Repo)
	data.Close()
	if err != nil {
		return conflict(err)
	}
	if source.ID != pin.SourceID || gitremote.ProjectKey(source.Origin) != row.Origin {
		return conflict(domain.Fail("BINDING_AMBIGUOUS", "The local repository mapping differs from the profile origin."))
	}
	_, err = root.Lstat(filepath.FromSlash(row.Path))
	if errors.Is(err, os.ErrNotExist) && bound == nil {
		if layout.categories == nil {
			layout.categories = cloneCategoryPaths(workspace, layout.desired)
		}
		_, _, problem := inspectCloneTarget(root, local, layout.categories, row.RootID, nil, row.Path, true)
		if problem != nil {
			row.Problem = problem
			return row, location
		}
		row.Action = "clone"
		return row, location
	}
	if err != nil {
		return conflict(domain.Fail("BINDING_AMBIGUOUS", "The bound checkout could not be inspected."))
	}
	seen, verified := observeCheckout(ctx, root, row.Path, placement.Repo, gitLabProject(source.Origin), &s.restoreGitConfig)
	if !verified {
		return conflict(domain.Fail("PATH_CONFLICT", "The destination already contains a folder without the required Git origin."))
	}
	for _, other := range local.Bindings {
		if other.EntityID != pin.PlacementID && domain.Fold(other.ActualPath) == domain.Fold(row.Path) {
			return conflict(domain.Fail("BINDING_AMBIGUOUS", "The checkout already belongs to another placement."))
		}
	}
	commitErr := s.verifyCheckoutCommit(ctx, root, row.Path, pin.Commit)
	if inspectWorktree && (bound == nil || matchesDirectoryDigest(bound, seen.DirectoryIdentity)) {
		checkout := s.inspectRestoreCheckout(ctx, root, seen, GitTarget{Repository: placement.Repo, GitLab: gitLabProject(source.Origin)})
		row.checkout = &checkout
		compareCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		distance := s.gitClient().CompareLocalCommits(compareCtx, filepath.Join(root.Name(), filepath.FromSlash(row.Path)), checkout.head, pin.Commit)
		row.distance = &distance
	}
	if commitErr != nil {
		return conflict(commitErr)
	}
	row.DirectoryID = seen.DirectoryIdentity
	if bound != nil {
		if !matchesDirectoryDigest(bound, seen.DirectoryIdentity) {
			return conflict(domain.Fail("BINDING_AMBIGUOUS", "The directory identity differs from the recorded binding."))
		}
		row.Action = "reuse"
	} else {
		row.Action = "bind"
	}
	return row, location
}

func profileRunName(jobID string) string {
	return "restore-profile-runs/" + jobID + ".json"
}

func profileLatestRunName(profileID string) string {
	return "restore-profile-runs/" + profileID + ".latest"
}

func (s *Store) LatestRestoreProfileRun(ctx context.Context, profileID string) (RestoreProfileRun, error) {
	jobID, err := s.latestRestoreProfileJob(ctx, profileID)
	if err != nil {
		return RestoreProfileRun{}, err
	}
	return s.restoreProfileRunFor(ctx, profileID, jobID)
}

func (s *Store) latestRestoreProfileJob(ctx context.Context, profileID string) (string, error) {
	var jobID string
	err := s.locked(ctx, false, func(root *os.Root) error {
		view, err := s.load(root, true)
		if err != nil {
			return err
		}
		for _, profile := range view.Snapshot.Catalog.Profiles {
			if profile.ID == profileID {
				raw, err := read(root, profileLatestRunName(profile.ID))
				if errors.Is(err, os.ErrNotExist) {
					break
				}
				jobID = string(raw)
				return err
			}
		}
		return domain.Fail("RESOURCE_NOT_FOUND", "This profile has no recorded restore on this device.")
	})
	return jobID, err
}

func (s *Store) restoreProfileRunFor(ctx context.Context, profileID, jobID string) (RestoreProfileRun, error) {
	run, err := s.RestoreProfileRun(ctx, jobID)
	if err == nil && run.ProfileID != profileID {
		return RestoreProfileRun{}, domain.Fail("SCHEMA_INVALID", "The latest restore does not match this profile.")
	}
	return run, err
}

func (s *Store) RestoreProfileRun(ctx context.Context, jobID string) (RestoreProfileRun, error) {
	var run RestoreProfileRun
	if !domain.ValidRequestID(jobID) {
		return run, domain.Fail("INVALID_ARGUMENT", "Select an approved restore job ID.")
	}
	err := s.locked(ctx, false, func(root *os.Root) error {
		if root == nil {
			return domain.Fail("RESOURCE_NOT_FOUND", "The restore execution has no recorded progress.")
		}
		data, err := read(root, profileRunName(jobID))
		if errors.Is(err, os.ErrNotExist) {
			return domain.Fail("RESOURCE_NOT_FOUND", "The restore execution has no recorded progress.")
		}
		if err != nil {
			return err
		}
		if err := s.checkDocument("restore-profile-run", data); err != nil {
			return err
		}
		if err := json.Unmarshal(data, &run); err != nil || run.JobID != jobID {
			return domain.Fail("SCHEMA_INVALID", "The restore progress does not match its job ID.")
		}
		return nil
	})
	if err != nil || !slices.ContainsFunc(run.Items, func(item RestoreProfileItem) bool { return item.State == "running" }) {
		return run, err
	}
	job, err := s.ApprovedJob(ctx, jobID)
	if err != nil || job.State == "running" {
		return run, err
	}
	for i := range run.Items {
		item := &run.Items[i]
		if item.State == "running" {
			item.State = "interrupted"
			item.Problem = gitProblem(domain.Fail("INTERRUPTED", "The execution ended before recording this placement's outcome. Review the saved plan and the current checkout."))
		}
	}
	return run, nil
}

func (s *Store) saveRestoreProfileRun(ctx context.Context, run RestoreProfileRun) error {
	data, err := domain.Encode(run)
	if err != nil {
		return err
	}
	if err := s.checkDocument("restore-profile-run", data); err != nil {
		return err
	}
	return s.locked(context.WithoutCancel(ctx), true, func(root *os.Root) error {
		if err := directory(root, "restore-profile-runs"); err != nil {
			return err
		}
		return atomic(root, profileRunName(run.JobID), data)
	})
}

func (s *Store) RunRestoreProfileWithLimit(ctx context.Context, id, approved string, limit int) (RestoreProfileRun, error) {
	limit, err := networkLimit(limit)
	if err != nil {
		return RestoreProfileRun{}, err
	}
	var run RestoreProfileRun
	if err := requireApprovedJob(ctx, true); err != nil {
		return run, domain.Fail("JOB_REQUIRED", "Submit the reviewed restore profile as an approved job.")
	}
	jobID := ctx.Value(approvedJobContextKey{}).(string)
	attempts, err := s.profileRestoreAttempts(ctx, id)
	if err != nil {
		return run, err
	}
	review, err := s.ReviewRestoreProfile(ctx, id)
	if err != nil {
		return run, err
	}
	if approved != review.Review {
		return run, domain.Fail("PLAN_STALE", "The restore profile or local evidence changed. Approve a fresh review.")
	}
	for _, row := range review.Rows {
		if previous := attempts[row.PlacementID]; previous != nil && row.Action != "reuse" &&
			previous.recoveryAction(row.PlacementID).Kind != "" {
			return run, domain.Fail("PLAN_BLOCKED", "Inspect the earlier restore operation before approving the remaining placements.")
		}
	}
	run = RestoreProfileRun{NetworkLimit: limit, Version: 1, JobID: jobID, ProfileID: id, Revision: review.Revision, Items: make([]RestoreProfileItem, len(review.Rows))}
	for i, row := range review.Rows {
		run.Items[i] = RestoreProfileItem{RestoreProfileRow: row, State: "pending"}
		if row.Action == "conflict" {
			run.Items[i].State = "blocked"
		}
	}
	if err := s.saveRestoreProfileRun(ctx, run); err != nil {
		return run, err
	}
	if err := s.locked(ctx, true, func(root *os.Root) error {
		return atomic(root, profileLatestRunName(run.ProfileID), []byte(run.JobID))
	}); err != nil {
		return run, err
	}
	ctx = context.WithValue(ctx, profileTrafficKey{}, &run.profileTraffic)
	objects := networkPool(review.Rows, limit)
	if objects != nil {
		defer objects.close()
		ctx = context.WithValue(ctx, profileObjectPoolKey{}, objects)
	}
	for i := range run.Items {
		item := &run.Items[i]
		if item.State == "blocked" {
			continue
		}
		if err := ctx.Err(); err != nil {
			return run, domain.Fail("CANCELLED", "Restore stopped. Review recorded items before approving the remainder.")
		}
		s.prepareProfileWindow(ctx, objects, review.Rows[i:], limit, &run.profileTraffic)
		if ctx.Err() != nil {
			return run, domain.Fail("CANCELLED", "Restore stopped during network preparation.")
		}
		workErr := s.restoreProfileItem(ctx, run, item)
		if workErr != nil && item.PlanID != "" && item.State == "pending" {
			// A journal write failed before execution; preserve the unstarted plan.
			return run, workErr
		}
		if workErr != nil {
			item.State, item.Problem = "failed", gitProblem(workErr)
			if item.PlanID != "" && (item.Problem.Code == "INTERRUPTED" || item.Problem.Code == "CANCELLED") {
				item.State = "interrupted"
			}
		}
		if err := s.saveRestoreProfileRun(ctx, run); err != nil {
			return run, err
		}
	}
	return run, nil
}

// Apply revalidates one approved placement against a fresh catalog per item.
func (item *RestoreProfileItem) currentPlacement(catalog domain.Catalog) profilePlacement {
	for i := range catalog.Workspaces {
		w := &catalog.Workspaces[i]
		if w.ID == item.WorkspaceID {
			if repo := editRepo(w, item.PlacementID); repo != nil {
				return profilePlacement{Workspace: w.ID, Repo: *repo}
			}
			break
		}
	}
	return profilePlacement{}
}

func (s *Store) restoreProfileItem(ctx context.Context, run RestoreProfileRun, item *RestoreProfileItem) error {
	view, err := s.Load(ctx)
	if err != nil {
		return err
	}
	catalog := view.Snapshot.Catalog
	index := slices.IndexFunc(catalog.Profiles, func(p domain.RestoreProfile) bool { return p.ID == run.ProfileID })
	if index < 0 || catalog.Profiles[index].Current().Revision != run.Revision {
		return domain.Fail("PLAN_STALE", "The approved restore profile revision is no longer current.")
	}
	placement := item.currentPlacement(catalog)
	fresh, _ := s.inspectProfilePlacement(ctx, view, profileReviewPaths{}, placement, item.RestoreProfileEntry, false)
	if domain.Hash(fresh) != domain.Hash(item.RestoreProfileRow) {
		return domain.Fail("PLAN_STALE", "This placement changed after approval. Review it again.")
	}
	if item.Action == "reuse" {
		item.State = "reused"
		return nil
	}
	request := domain.StableID("req", []string{run.JobID, item.PlacementID})
	change := Change{WorkspaceID: item.WorkspaceID, RequestID: request}
	apply := func() error { return nil }
	if item.Action == "bind" {
		change.Command = "repo.bind"
		change.Arguments = map[string]any{"repositoryId": item.PlacementID, "relativePath": item.Path,
			"expectedDirectoryIdentity": item.DirectoryID, "expectedCommit": item.Commit, "expectedRemote": item.Origin}
		change.RequestDigest = domain.Hash(change.Arguments)
		plan, err := s.Prepare(ctx, change, true)
		if err != nil {
			return err
		}
		if plan.File == nil || plan.File.RootIdentity != item.RootID || plan.Plan.CatalogRevision != view.Snapshot.CatalogRevision() || plan.Plan.State != "ready" {
			return domain.Fail("PLAN_STALE", "The binding plan no longer matches the approved placement.")
		}
		item.PlanID = plan.Plan.ID
		apply = func() error {
			_, err := s.Apply(ctx, item.PlanID, request, change.RequestDigest, item.WorkspaceID)
			return err
		}
	} else {
		change.Command = "repo.clone"
		change.Arguments = map[string]any{"repositoryIds": []string{item.PlacementID}, "checkoutRevision": item.Commit,
			"expectedRemote": item.Origin, "expectedSourceId": item.SourceID}
		if item.Role == "upstream" {
			change.Arguments["expectedUpstream"] = item.Remote
		}
		change.RequestDigest = domain.Hash(change.Arguments)
		plan, err := s.GitPrepare(ctx, change, true)
		if err != nil {
			return err
		}
		if plan.RootIdentity != item.RootID || len(plan.Targets) != 1 || plan.Targets[0].Path != item.Path ||
			plan.Targets[0].Error != nil || plan.Plan.CatalogRevision != view.Snapshot.CatalogRevision() || plan.Plan.State != "ready" {
			return domain.Fail("PLAN_STALE", "The clone plan no longer matches the approved destination.")
		}
		item.PlanID = plan.Plan.ID
		apply = func() error {
			batch, err := s.GitApply(ctx, plan, request, change.RequestDigest)
			if err != nil {
				return err
			}
			if len(batch.Items) != 1 || batch.Items[0].State != "succeeded" {
				if len(batch.Items) == 1 && batch.Items[0].Error != nil {
					return domain.Fail(batch.Items[0].Error.Code, batch.Items[0].Error.Message)
				}
				return domain.Fail("INTERRUPTED", "The clone outcome could not be confirmed. Inspect the recorded plan.")
			}
			return nil
		}
	}
	item.State = "running"
	if err := s.saveRestoreProfileRun(ctx, run); err != nil {
		item.State = "pending"
		return err
	}
	if err := apply(); err != nil {
		return err
	}
	item.State = "succeeded"
	return nil
}

func (r *RestoreProfileReview) checkLocation(locations map[string]int, location string, row *RestoreProfileRow) int {
	if location != "" {
		if prior, exists := locations[location]; exists {
			problem := gitProblem(domain.Fail("PATH_CONFLICT", "Multiple placements resolve to the same local directory."))
			r.Rows[prior].Action, r.Rows[prior].Problem = "conflict", problem
			row.Action, row.Problem = "conflict", problem
			return prior
		} else {
			locations[location] = len(r.Rows)
		}
	}
	return -1
}
