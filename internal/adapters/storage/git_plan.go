package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"warigari/internal/adapters/discovery"
	"warigari/internal/adapters/fileops"
	"warigari/internal/adapters/gitclient"
	"warigari/internal/adapters/gitremote"
	"warigari/internal/domain"
)

func (s *Store) makeGitPlan(ctx context.Context, view View, change Change, seed *GitPlan) (GitPlan, error) {
	p := GitPlan{Format: "warigari.git-plan", Version: 1, Command: change.Command, Arguments: change.Arguments, RequestID: change.RequestID, Digest: change.RequestDigest, Targets: []GitTarget{}, Draft: snapshotForPlan(view.Snapshot)}
	p.Offline = ctx.Value(offlineSeedKey{}) != nil
	w, local := p.Draft.Find(change.WorkspaceID)
	if w == nil || local == nil {
		return p, domain.Fail("RESOURCE_NOT_FOUND", "Select an explicitly configured workspace.")
	}
	policy, err := s.policy(view)
	if err != nil {
		return p, err
	}
	omit := policy.omitted(w, local)
	p.PolicyRevision = policy.Revision

	p.Root = local.Root
	root, e := os.OpenRoot(local.Root)
	if e != nil {
		return p, e
	}
	defer root.Close()
	p.RootIdentity, e = fileops.ID(root, ".")
	if e != nil {
		return p, e
	}
	p.Plan = Plan{Format: "warigari.plan", Version: 1, ID: domain.ID("plan"), DeviceID: view.Snapshot.Local.DeviceID, WorkspaceID: w.ID, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano), State: "ready", CatalogRevision: view.Snapshot.CatalogRevision(), LocalRevision: view.Snapshot.Local.Revision, Actions: []map[string]any{}, Preconditions: []any{}, Conflicts: []any{}}
	if seed != nil {
		p.Plan.ID = seed.Plan.ID
		p.Plan.CreatedAt = seed.Plan.CreatedAt
	}
	ids := []string{}
	raw, _ := json.Marshal(change.Arguments["repositoryIds"])
	_ = json.Unmarshal(raw, &ids)
	all, _ := change.Arguments["all"].(bool)
	newOrigin, err := newCloneProject(change.Arguments)
	if err != nil {
		return p, err
	}
	if newOrigin != nil {
		if change.Command != "repo.clone" || len(ids) != 0 || all {
			return p, domain.Fail("INVALID_ARGUMENT", "Choose one new clone source or explicitly select existing projects.")
		}
		id := domain.ID("repo")
		if seed != nil && len(seed.Targets) == 1 {
			id = seed.Targets[0].Repository.ID
		}
		if editRepo(w, id) != nil {
			return p, domain.Fail("PLAN_STALE", "The new clone already has a catalog placement. Review that placement.")
		}
		name := argString(change.Arguments, "directoryName")
		if name == "" {
			name = cloneProjectName(newOrigin)
		}
		source := domain.RepositorySource{ID: domain.StableID("src", id), Origin: newOrigin}
		repository := domain.Repository{ID: id, CategoryID: argParent(change.Arguments, "categoryId"), DirectoryName: name, GitHub: domain.GitHubProjection(source)}
		if p.Draft.Catalog.Version == 2 {
			repository.Source = &source
		}
		w.Repositories = append(w.Repositories, repository)
		ids = []string{id}
		p.Draft.Refresh()
		if e = s.Validator.CheckTyped("catalog", p.Draft.Catalog, nil); e != nil {
			return p, e
		}
	}
	if all {
		for _, r := range w.Repositories {
			if omit[r.ID] == "" {
				ids = append(ids, r.ID)
			}
		}
	}
	revision := argString(change.Arguments, "checkoutRevision")
	branch := argString(change.Arguments, "branch")
	if branch != "" && (!gitclient.ValidBranchName(branch) || len(ids) != 1 || revision != "" || change.Command != "repo.clone") {
		return p, domain.Fail("INVALID_ARGUMENT", "Choose one clone and a literal branch name.")
	}
	if (revision != "" && !validRestoreRevision(revision)) ||
		((revision != "" || argString(change.Arguments, "expectedRemote") != "") && (len(ids) != 1 || change.Command != "repo.clone")) {
		return p, domain.Fail("INVALID_ARGUMENT", "Choose exactly one repository for this restore revision.")
	}
	if len(ids) == 0 || len(ids) > gitPlanTargetLimit {
		return p, domain.Fail("INVALID_ARGUMENT", "Explicitly select 1–128 repositories or all within that limit.")
	}
	data, e := os.OpenRoot(s.Directory)
	if e != nil {
		return p, e
	}
	defer data.Close()
	seen := map[string]bool{}
	desired := domain.WorkspacePaths(*w)
	categories := cloneCategoryPaths(w, desired)
	for _, id := range ids {
		if omit[id] != "" {
			return p, excludedError()
		}
		if seen[id] {
			return p, domain.Fail("INVALID_ARGUMENT", "Duplicate repository selection.")
		}
		seen[id] = true
		r := editRepo(w, id)
		if r == nil {
			return p, domain.Fail("RESOURCE_NOT_FOUND", "A selected repository is outside this workspace.")
		}
		t := GitTarget{Repository: *r, Path: desired[id], Status: gitclient.Unknown(id, domain.Fail("GIT_UPSTREAM_MISSING", "Status is not available yet."))}
		source, err := repositorySource(data, *r)
		if err != nil {
			return p, err
		}
		if newOrigin != nil {
			if source.Origin != nil && gitremote.ProjectKey(source.Origin) != gitremote.ProjectKey(newOrigin) {
				return p, domain.Fail("PLAN_STALE", "The new clone source conflicts with the recorded mapping.")
			}
			source.Origin = newOrigin
		}
		t.GitLab = gitLabProject(source.Origin)
		b := binding(local, id)
		if change.Command == "repo.clone" {
			if !restoreCloneSourceMatches(r, change.Arguments) ||
				(argString(change.Arguments, "expectedSourceId") != "" && !restoreCommit.MatchString(revision)) {
				return p, domain.Fail("PLAN_STALE", "The reviewed repository source or pinned revision is unavailable.")
			}
			if remote := argString(change.Arguments, "expectedRemote"); remote != "" && remote != gitremote.ProjectKey(source.Origin) {
				return p, domain.Fail("PLAN_STALE", "The registered remote no longer matches the restore file.")
			}
			t.Path = pinnedClonePath(change.Arguments, t.Path)
			if argString(change.Arguments, "alternateName") != "" {
				b = nil
				if e := alternateCloneAvailable(local, desired, t.Path); e != nil {
					return p, e
				}
			}
			t.ParentIdentity, t.CreateParents, t.Error = inspectCloneTarget(root, local, categories, p.RootIdentity, b, t.Path, source.Origin != nil)
			if argString(change.Arguments, "alternateName") != "" && len(t.CreateParents) != 0 {
				t.CreateParents = nil
				t.Error = gitProblem(domain.Fail("PLAN_BLOCKED", "Place the parent category before making an alternate checkout."))
			}
		} else if b == nil || b.DirectoryIdentity == nil || b.Orphaned {
			t.Error = gitProblem(domain.Fail("BINDING_AMBIGUOUS", "Explicitly verify this repository binding first."))
		} else {
			t.Path = b.ActualPath
			t.Identity, e = fileops.ID(root, t.Path)
			if e != nil || !matchesNativeDirectoryIdentity(b, t.Identity) {
				t.Error = gitProblem(domain.Fail("BINDING_AMBIGUOUS", "This directory no longer matches the recorded native identity."))
			}
		}
		p.Targets = append(p.Targets, t)
	}
	if p.Command != "repo.clone" {
		if err := s.inspectGitPlan(ctx, root, &p); err != nil {
			return p, err
		}
	}
	p.buildGitActions(seed)
	p.Draft.Refresh()
	p.Plan.TargetCatalogRevision = p.Draft.CatalogRevision()
	p.Plan.TargetLocalRevision = p.Draft.Local.Revision
	return p, s.validateGitPlan(p)
}

// Inspect independent checkouts concurrently. Each worker owns one target at
// a time. Action order and preconditions are derived only after all reads finish.
func (s *Store) inspectGitPlan(ctx context.Context, root *os.Root, p *GitPlan) error {
	jobs := make(chan *GitTarget, len(p.Targets))
	for i := range p.Targets {
		if p.Targets[i].Error == nil {
			jobs <- &p.Targets[i]
		}
	}
	close(jobs)
	var workers sync.WaitGroup
	verb := strings.TrimPrefix(p.Command, "repo.")
	for range min(len(jobs), gitConcurrency(p.Arguments)) {
		workers.Go(func() {
			for t := range jobs {
				if ctx.Err() != nil {
					return
				}
				var observed discovery.Candidate
				st, err := s.inspectGitCheckout(ctx, root, *t, nil, &observed)
				t.Status, t.Evidence = st, observed.Evidence
				if err == nil {
					if remotes := checkoutRemotes(observed); len(remotes) != 0 {
						directory := filepath.Join(root.Name(), filepath.FromSlash(t.Path))
						route, routeErr := s.gitClient().ReviewCheckoutRoute(ctx, directory, verb, st, remotes, gitremote.Key(t.Repository.GitHub, t.GitLab))
						err = routeErr
						if err == nil {
							t.Route = &route
						}
					}
				}
				t.Error = gitProblem(err)
			}
		})
	}
	workers.Wait()
	if ctx.Err() != nil {
		return domain.Fail("CANCELLED", "Git plan inspection was cancelled.")
	}
	return nil
}

func (p *GitPlan) buildGitActions(seed *GitPlan) {
	p.Plan.Actions = p.Plan.Actions[:0]
	p.Plan.Preconditions = p.Plan.Preconditions[:0]
	for _, t := range p.Targets {
		id := t.Repository.ID
		kind := "git-" + strings.TrimPrefix(p.Command, "repo.")
		action := map[string]any{"id": fmt.Sprintf("act_%d", len(p.Plan.Actions)+1), "kind": kind, "dependsOn": []string{}, "entityId": id}
		if p.Command == "repo.clone" {
			action["kind"] = "clone"
			action["to"] = t.Path
			p.Plan.Preconditions = append(p.Plan.Preconditions, map[string]any{"actionId": action["id"], "kind": "destination-absent", "evidence": domain.Hash(append([]string{t.Path, t.ParentIdentity}, t.CreateParents...))})
		} else if p.Command == "repo.pull" || p.Command == "repo.push" {
			p.Plan.Preconditions = append(p.Plan.Preconditions, map[string]any{"actionId": action["id"], "kind": "git-head", "evidence": domain.Hash(t.Status.Head)})
		}
		if seed != nil && len(seed.Plan.Actions) > len(p.Plan.Actions) {
			action["id"] = seed.Plan.Actions[len(p.Plan.Actions)]["id"]
			if len(p.Plan.Preconditions) > 0 {
				p.Plan.Preconditions[len(p.Plan.Preconditions)-1].(map[string]any)["actionId"] = action["id"]
			}
		}
		p.Plan.Actions = append(p.Plan.Actions, action)
	}
}

func argParent(args map[string]any, key string) *string {
	if value, ok := args[key].(string); ok && value != "" {
		return &value
	}
	return nil
}
func (s *Store) GitPrepare(ctx context.Context, c Change, persist bool) (GitPlan, error) {
	var result GitPlan
	read := func(root *os.Root) (View, error) {
		view, e := s.load(root, true)
		if e != nil {
			return view, e
		}
		if e = s.guardSync(root); e != nil {
			return view, e
		}
		if e = s.guardFileOperations(root); e != nil {
			return view, e
		}
		return view, nil
	}
	replay := func(root *os.Root) (GitPlan, error) {
		plans, e := s.gitPlans(root)
		if e != nil {
			return GitPlan{}, e
		}
		for _, p := range plans {
			if p.RequestID != c.RequestID {
				continue
			}
			if p.Digest != c.RequestDigest {
				return GitPlan{}, domain.Fail("REQUEST_ID_REUSED", "This Git request ID has another body.")
			}
			return p, nil
		}
		return GitPlan{}, nil
	}
	var view View
	e := s.locked(ctx, persist, func(root *os.Root) error {
		var err error
		view, err = read(root)
		if err != nil {
			return err
		}
		result, err = replay(root)
		return err
	})
	if e != nil || result.Plan.ID != "" {
		return result, e
	}
	result, e = s.makeGitPlan(ctx, view, c, nil)
	if e != nil {
		return result, e
	}
	e = s.locked(ctx, persist, func(root *os.Root) error {
		current, e := read(root)
		if e != nil {
			return e
		}
		prior, e := replay(root)
		if e != nil {
			return e
		}
		if prior.Plan.ID != "" {
			result = prior
			return nil
		}
		policy, e := readPolicy(root, current.Snapshot.Local.DeviceID)
		if e != nil {
			return e
		}
		if policy.Revision != result.PolicyRevision {
			return policyChanged()
		}
		if result.Plan.DeviceID != current.Snapshot.Local.DeviceID ||
			result.Plan.CatalogRevision != current.Snapshot.CatalogRevision() ||
			result.Plan.LocalRevision != current.Snapshot.Local.Revision {
			return domain.Fail("PLAN_STALE", "Workspace settings changed during Git planning. Review a fresh plan.")
		}
		workspace, e := os.OpenRoot(result.Root)
		if e != nil {
			return domain.Fail("PLAN_STALE", "The workspace root changed during Git planning. Review a fresh plan.")
		}
		defer workspace.Close()
		if id, err := fileops.ID(workspace, "."); err != nil || id != result.RootIdentity {
			return domain.Fail("PLAN_STALE", "The workspace root changed during Git planning. Review a fresh plan.")
		}
		if !persist {
			return nil
		}
		if e = directory(root, "git-plans"); e != nil {
			return e
		}
		raw, e := domain.Encode(result)
		if e != nil {
			return e
		}
		return atomic(root, "git-plans/"+result.Plan.ID+".json", raw)
	})
	return result, e
}
func (s *Store) GitPlans(ctx context.Context) ([]GitPlan, error) {
	var result []GitPlan
	e := s.locked(ctx, false, func(root *os.Root) error {
		var e error
		result, e = s.gitPlans(root)
		if e != nil {
			return e
		}
		batches, e := s.gitBatches(root)
		if e != nil {
			return e
		}
		for i := range result {
			for _, b := range batches {
				if b.Plan.Plan.ID != result[i].Plan.ID {
					continue
				}
				state := map[string]string{"succeeded": "applied", "partially-succeeded": "partially-applied", "failed": "failed", "cancelled": "cancelled", "interrupted": "interrupted"}[b.State]
				if state != "" {
					result[i].Plan.State = state
				}
			}
		}
		return nil
	})
	return result, e
}
func (s *Store) GitPlan(ctx context.Context, id string) (*GitPlan, error) {
	plans, e := s.GitPlans(ctx)
	if e != nil {
		return nil, e
	}
	for _, p := range plans {
		if p.Plan.ID == id {
			return &p, nil
		}
	}
	return nil, nil
}
func gitFingerprint(p GitPlan) string {
	p = domain.Clone(p)
	p.Plan.CreatedAt = ""
	p.Draft.Receipts = []domain.Receipt{}
	p.Draft.ReceiptIndex = ""
	for i := range p.Targets {
		p.Targets[i].Status.ObservedAt = ""
		p.Targets[i].Status.FetchedAt = nil
		p.Targets[i].Status.State = "unavailable"
	}
	return domain.Hash(p)
}
