package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/gofrs/flock"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	syncatomic "sync/atomic"
	"syscall"
	"time"
	"warigari/internal/adapters/discovery"
	"warigari/internal/adapters/fileops"
	"warigari/internal/adapters/gitclient"
	"warigari/internal/adapters/gitremote"
	"warigari/internal/domain"
)

type GitTarget struct {
	GitLab         string                   `json:"gitlab,omitempty"`
	Repository     domain.Repository        `json:"repository"`
	Path           string                   `json:"path"`
	Identity       string                   `json:"identity"`
	Evidence       string                   `json:"evidence"`
	ParentIdentity string                   `json:"parentIdentity"`
	CreateParents  []string                 `json:"createParents,omitempty"`
	Status         gitclient.Status         `json:"status"`
	Route          *gitclient.CheckoutRoute `json:"checkoutRoute,omitempty"`
	Error          *domain.Diagnostic       `json:"error"`
}
type GitPlan struct {
	Offline      bool            `json:"offline,omitempty"`
	Format       string          `json:"format"`
	Version      int             `json:"schemaVersion"`
	Plan         Plan            `json:"plan"`
	Command      string          `json:"command"`
	Arguments    map[string]any  `json:"arguments"`
	RequestID    string          `json:"requestId"`
	Digest       string          `json:"requestDigest"`
	Root         string          `json:"root"`
	RootIdentity string          `json:"rootIdentity"`
	Targets      []GitTarget     `json:"targets"`
	Draft        domain.Snapshot `json:"draft"`
}
type GitItem struct {
	EntityID              string             `json:"entityId"`
	State                 string             `json:"status"`
	Error                 *domain.Diagnostic `json:"error"`
	Status                *gitclient.Status  `json:"gitStatus"`
	StageIdentity         string             `json:"stageIdentity"`
	ParentStageIdentities []string           `json:"parentStageIdentities,omitempty"`
	Published             bool               `json:"published"`
}
type GitBatch struct {
	Format    string    `json:"format"`
	Version   int       `json:"schemaVersion"`
	ID        string    `json:"id"`
	DeviceID  string    `json:"deviceId"`
	Plan      GitPlan   `json:"plan"`
	RequestID string    `json:"requestId"`
	Digest    string    `json:"requestDigest"`
	State     string    `json:"state"`
	Started   string    `json:"startedAt"`
	Finished  *string   `json:"finishedAt"`
	Cancel    bool      `json:"cancelRequested"`
	Items     []GitItem `json:"items"`
}

func gitProblem(e error) *domain.Diagnostic {
	if e == nil {
		return nil
	}
	var f *domain.Fault
	if errors.As(e, &f) {
		return &domain.Diagnostic{Code: f.Code, Message: f.Message}
	}
	return &domain.Diagnostic{Code: "IO_FAILED", Message: "Local operation evidence or files could not be accessed safely."}
}
func (s *Store) gitClient() *gitclient.Client {
	if s.Git != nil {
		return s.Git
	}
	return gitclient.New()
}
func gitVerb(command string) bool {
	return command == "repo.clone" || command == "repo.fetch" || command == "repo.pull" || command == "repo.push"
}
func (s *Store) gitPlans(root *os.Root) ([]GitPlan, error) {
	result := []GitPlan{}
	if root == nil {
		return result, nil
	}
	entries, e := list(root, "git-plans")
	if errors.Is(e, os.ErrNotExist) {
		return result, nil
	}
	if e != nil {
		return nil, e
	}
	for _, entry := range entries {
		if !planFile.MatchString(entry.Name()) {
			continue
		}
		raw, e := read(root, "git-plans/"+entry.Name())
		if e != nil {
			return nil, e
		}
		if e = s.checkDocument("git-plan", raw); e != nil {
			return nil, e
		}
		var p GitPlan
		_ = json.Unmarshal(raw, &p)
		if p.Plan.ID+".json" != entry.Name() {
			return nil, domain.Fail("SCHEMA_INVALID", "Git plan identity does not match its file.")
		}
		if e = s.validateGitPlan(p); e != nil {
			return nil, e
		}
		result = append(result, p)
	}
	return result, nil
}
func (s *Store) validateGitPlan(p GitPlan) error {
	if !gitVerb(p.Command) || p.Plan.WorkspaceID == "" || p.Root == "" || !filepath.IsAbs(p.Root) {
		return domain.Fail("SCHEMA_INVALID", "Invalid Git plan boundary.")
	}
	if e := s.Validator.CheckTyped("plan", p.Plan, nil); e != nil {
		return e
	}
	if e := s.Validator.CheckTyped("request", map[string]any{"apiVersion": 1, "requestId": p.RequestID, "command": p.Command, "workspaceId": p.Plan.WorkspaceID, "mode": "plan", "arguments": p.Arguments}, nil); e != nil {
		return e
	}
	raw, _ := domain.Encode(p.Draft)
	if _, e := s.snapshot(raw); e != nil {
		return e
	}
	w, local := p.Draft.Find(p.Plan.WorkspaceID)
	if w == nil || local == nil || local.Root != p.Root || p.Draft.Local.DeviceID != p.Plan.DeviceID || p.Plan.TargetCatalogRevision != p.Draft.CatalogRevision() || p.Plan.TargetLocalRevision != p.Draft.Local.Revision || len(p.Targets) != len(p.Plan.Actions) {
		return domain.Fail("SCHEMA_INVALID", "Git plan metadata associations do not match its draft.")
	}
	desired := domain.WorkspacePaths(*w)
	categories := cloneCategoryPaths(w, desired)
	seen := map[string]bool{}
	for i, t := range p.Targets {
		if e := fileops.Relative(t.Path, false); e != nil {
			return e
		}
		r := editRepo(w, t.Repository.ID)
		if r == nil || domain.Hash(r) != domain.Hash(t.Repository) || t.Status.RepositoryID != t.Repository.ID || seen[t.Repository.ID] || p.Plan.Actions[i]["entityId"] != t.Repository.ID {
			return domain.Fail("SCHEMA_INVALID", "Git plan target identities differ from their catalog selection.")
		}
		if t.GitLab != "" && (t.Repository.GitHub != nil || !gitremote.GitLabProject(t.GitLab) || strings.ToLower(t.GitLab) != t.GitLab) {
			return domain.Fail("SCHEMA_INVALID", "The GitLab clone mapping is invalid.")
		}
		if shared := gitLabProject(domain.RepositorySourceFor(*r).Origin); shared != "" && shared != t.GitLab {
			return domain.Fail("SCHEMA_INVALID", "The GitLab plan target differs from the shared source.")
		}
		if gitlab := argString(p.Arguments, "gitlab"); gitlab != "" && strings.ToLower(gitlab) != t.GitLab {
			return domain.Fail("SCHEMA_INVALID", "The GitLab plan target differs from the requested project.")
		}
		seen[t.Repository.ID] = true
		if p.Command == "repo.clone" {
			if t.Path != pinnedClonePath(p.Arguments, desired[t.Repository.ID]) || p.Plan.Actions[i]["to"] != t.Path || !validCloneParents(p, local, categories, t) {
				return domain.Fail("SCHEMA_INVALID", "Clone placement differs from its planned action or category bindings.")
			}
		} else if len(t.CreateParents) != 0 {
			return domain.Fail("SCHEMA_INVALID", "Only clone plans can create parent categories.")
		} else if t.Error == nil {
			b := binding(local, t.Repository.ID)
			if b == nil || b.ActualPath != t.Path || !matchesNativeDirectoryIdentity(b, t.Identity) {
				return domain.Fail("SCHEMA_INVALID", "Git plan source does not match its native binding.")
			}
		}
	}
	return nil
}
func (s *Store) gitBatches(root *os.Root) ([]GitBatch, error) {
	result := []GitBatch{}
	if root == nil {
		return result, nil
	}
	entries, e := list(root, "git-operations")
	if errors.Is(e, os.ErrNotExist) {
		return result, nil
	}
	if e != nil {
		return nil, e
	}
	for _, entry := range entries {
		if !operationFile.MatchString(entry.Name()) {
			continue
		}
		b, e := s.readGitBatchFile(root, strings.TrimSuffix(entry.Name(), ".json"))
		if e != nil {
			return nil, e
		}
		result = append(result, b)
	}
	return result, nil
}

func (s *Store) readGitBatchFile(root *os.Root, id string) (GitBatch, error) {
	name := id + ".json"
	if !operationFile.MatchString(name) {
		return GitBatch{}, domain.Fail("SCHEMA_INVALID", "Invalid Git operation identity.")
	}
	raw, err := read(root, "git-operations/"+name)
	if err != nil {
		return GitBatch{}, err
	}
	return s.decodeGitBatch(raw, id)
}

func (s *Store) decodeGitBatch(raw []byte, id string) (GitBatch, error) {
	if err := s.checkDocument("git-batch", raw); err != nil {
		return GitBatch{}, err
	}
	var b GitBatch
	_ = json.Unmarshal(raw, &b)
	if b.ID != id || b.DeviceID != b.Plan.Plan.DeviceID || len(b.Items) != len(b.Plan.Targets) {
		return GitBatch{}, domain.Fail("SCHEMA_INVALID", "Invalid Git operation associations.")
	}
	if err := s.validateGitPlan(b.Plan); err != nil {
		return GitBatch{}, err
	}
	for i, item := range b.Items {
		if item.EntityID != b.Plan.Targets[i].Repository.ID || len(item.ParentStageIdentities) > len(b.Plan.Targets[i].CreateParents) || (len(item.ParentStageIdentities) > 0 && item.StageIdentity == "") {
			return GitBatch{}, domain.Fail("SCHEMA_INVALID", "Git selection identity changed.")
		}
	}
	return b, nil
}

func (s *Store) saveGit(root *os.Root, b GitBatch) error {
	raw, _ := domain.Encode(b)
	if e := s.checkDocument("git-batch", raw); e != nil {
		return e
	}
	if e := directory(root, "git-operations"); e != nil {
		return e
	}
	return atomic(root, "git-operations/"+b.ID+".json", raw)
}
func openGitCloneRoot(batch GitBatch) (*os.Root, error) {
	root, err := os.OpenRoot(batch.Plan.Root)
	if errors.Is(err, os.ErrNotExist) && batch.State != "running" && batch.State != "interrupted" {
		// A completed batch cannot reconcile against a root that has been moved.
		return nil, nil
	}
	return root, err
}

func (s *Store) guardGit(root *os.Root) error {
	batches, e := s.gitBatches(root)
	if e != nil {
		return e
	}
	for _, b := range batches {
		if b.Plan.Command == "repo.clone" {
			for i, item := range b.Items {
				if item.StageIdentity != "" && !item.Published {
					workspace, e := openGitCloneRoot(b)
					if e != nil {
						return e
					}
					if workspace == nil {
						continue
					}
					actual, err := fileops.ID(workspace, b.Plan.Targets[i].Path)
					_ = workspace.Close()
					if err == nil && actual == item.StageIdentity {
						return &OperationError{Fault: &domain.Fault{Code: "STATE_LOCKED", Message: "An interrupted clone placement must be reconciled through operation inspection before changing files."}, OperationID: b.ID}
					}
				}
			}
		}
		if b.State == "running" || b.State == "interrupted" {
			return &OperationError{Fault: &domain.Fault{Code: "STATE_LOCKED", Message: "Git work is running or interrupted. Inspect and stop its operation before changing folders or settings."}, OperationID: b.ID}
		}
	}
	return nil
}
func (s *Store) gitSafe(ctx context.Context, root *os.Root, target GitTarget) (gitclient.Status, error) {
	return s.gitSafeWithConfigCache(ctx, root, target, nil)
}

func (s *Store) gitSafeWithConfigCache(ctx context.Context, root *os.Root, target GitTarget, cache *discovery.GitConfigCache) (gitclient.Status, error) {
	return s.inspectGitCheckout(ctx, root, target, cache, nil)
}

func (s *Store) inspectGitCheckout(ctx context.Context, root *os.Root, target GitTarget, cache *discovery.GitConfigCache, observation *discovery.Candidate) (gitclient.Status, error) {
	unavailable := func(err error) (gitclient.Status, error) {
		return gitclient.Unknown(target.Repository.ID, err), err
	}
	if e := fileops.Relative(target.Path, false); e != nil {
		return unavailable(e)
	}
	id, e := fileops.ID(root, target.Path)
	if e != nil || id != target.Identity {
		return unavailable(domain.Fail("BINDING_AMBIGUOUS", "The repository directory no longer matches its native binding."))
	}
	observed, e := cache.Observe(ctx, root, target.Path)
	if observation != nil {
		*observation = observed
	}
	if e != nil {
		return unavailable(e)
	}
	if !observedRemoteMatches(observed, target.Repository, target.GitLab) {
		return unavailable(domain.Fail("GIT_STRUCTURE_UNSUPPORTED", "Only a verified ordinary repository matching its catalog identity is supported."))
	}
	if target.Evidence != "" && observed.Evidence != target.Evidence {
		return unavailable(domain.Fail("PLAN_STALE", "Repository configuration or HEAD evidence changed."))
	}
	marker, e := fileops.FirstGitMarker(root, target.Path)
	if e != nil {
		return unavailable(e)
	}
	if marker != fileops.NoGitMarker {
		return unavailable(domain.Fail("GIT_IN_PROGRESS", "Git locks, in-progress work, or special administration block this operation."))
	}
	for _, area := range []string{"objects", "refs", "logs"} {
		p := path.Join(target.Path, ".git", area)
		if _, e := root.Lstat(filepath.FromSlash(p)); errors.Is(e, os.ErrNotExist) {
			continue
		}
		if e := discovery.NoLinks(root, p, true); e != nil {
			return unavailable(domain.Fail("GIT_STRUCTURE_UNSUPPORTED", "Linked Git administration is unsupported."))
		}
	}
	return s.gitClient().Status(ctx, filepath.Join(root.Name(), filepath.FromSlash(target.Path)), target.Repository.ID, nil)
}

const gitPlanTargetLimit = 128

func (s *Store) makeGitPlan(ctx context.Context, view View, change Change, seed *GitPlan) (GitPlan, error) {
	p := GitPlan{Format: "warigari.git-plan", Version: 1, Command: change.Command, Arguments: change.Arguments, RequestID: change.RequestID, Digest: change.RequestDigest, Targets: []GitTarget{}, Draft: snapshotForPlan(view.Snapshot)}
	p.Offline = ctx.Value(offlineSeedKey{}) != nil
	w, local := p.Draft.Find(change.WorkspaceID)
	if w == nil || local == nil {
		return p, domain.Fail("RESOURCE_NOT_FOUND", "Select an explicitly configured workspace.")
	}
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
			ids = append(ids, r.ID)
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
			} else {
				var observed discovery.Candidate
				t.Status, e = s.inspectGitCheckout(ctx, root, t, nil, &observed)
				t.Evidence = observed.Evidence
				if e == nil {
					if remotes := checkoutRemotes(observed); len(remotes) != 0 {
						directory := filepath.Join(root.Name(), filepath.FromSlash(t.Path))
						route, routeErr := s.gitClient().ReviewCheckoutRoute(ctx, directory, strings.TrimPrefix(change.Command, "repo."), t.Status,
							remotes, gitremote.Key(t.Repository.GitHub, t.GitLab))
						e = routeErr
						if e == nil {
							t.Route = &route
						}
					}
				}
				t.Error = gitProblem(e)
			}
		}
		kind := "git-" + strings.TrimPrefix(change.Command, "repo.")
		action := map[string]any{"id": fmt.Sprintf("act_%d", len(p.Plan.Actions)+1), "kind": kind, "dependsOn": []string{}, "entityId": id}
		if change.Command == "repo.clone" {
			action["kind"] = "clone"
			action["to"] = t.Path
			p.Plan.Preconditions = append(p.Plan.Preconditions, map[string]any{"actionId": action["id"], "kind": "destination-absent", "evidence": domain.Hash(append([]string{t.Path, t.ParentIdentity}, t.CreateParents...))})
		} else if change.Command == "repo.pull" || change.Command == "repo.push" {
			p.Plan.Preconditions = append(p.Plan.Preconditions, map[string]any{"actionId": action["id"], "kind": "git-head", "evidence": domain.Hash(t.Status.Head)})
		}
		if seed != nil && len(seed.Plan.Actions) > len(p.Plan.Actions) {
			action["id"] = seed.Plan.Actions[len(p.Plan.Actions)]["id"]
			if len(p.Plan.Preconditions) > 0 {
				p.Plan.Preconditions[len(p.Plan.Preconditions)-1].(map[string]any)["actionId"] = action["id"]
			}
		}
		p.Plan.Actions = append(p.Plan.Actions, action)
		p.Targets = append(p.Targets, t)
	}
	p.Draft.Refresh()
	p.Plan.TargetCatalogRevision = p.Draft.CatalogRevision()
	p.Plan.TargetLocalRevision = p.Draft.Local.Revision
	return p, s.validateGitPlan(p)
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
func (s *Store) GitApply(ctx context.Context, p GitPlan, requestID, digest string) (GitBatch, error) {
	if p.Offline && ctx.Value(offlineSeedKey{}) == nil {
		return GitBatch{}, domain.Fail("PLAN_BLOCKED", "Resume with the verified offline package.")
	}
	var batch GitBatch
	created := false
	e := s.locked(ctx, true, func(root *os.Root) error {
		view, e := s.load(root, true)
		if e != nil {
			return e
		}
		if e := requireApprovedJob(ctx, view.Snapshot.Catalog.Version == 2 && p.Command == "repo.clone"); e != nil {
			return e
		}
		if e = s.guardSync(root); e != nil {
			return e
		}
		if e = s.guardFileOperations(root); e != nil {
			return e
		}
		batches, e := s.gitBatches(root)
		if e != nil {
			return e
		}
		for _, b := range batches {
			if b.RequestID == requestID {
				if b.Digest != digest {
					return domain.Fail("REQUEST_ID_REUSED", "This execution ID has another body.")
				}
				batch = b
				return nil
			}
			if b.Plan.Plan.ID == p.Plan.ID {
				batch = b
				return nil
			}
		}
		if p.Plan.DeviceID != view.Snapshot.Local.DeviceID {
			return domain.Fail("PLAN_DEVICE_MISMATCH", "This plan belongs to another device.")
		}
		if p.Plan.State != "ready" {
			return domain.Fail("PLAN_BLOCKED", "This Git plan cannot execute.")
		}
		if p.Plan.CatalogRevision != view.Snapshot.CatalogRevision() || p.Plan.LocalRevision != view.Snapshot.Local.Revision {
			return domain.Fail("PLAN_STALE", "Workspace settings changed after Git planning.")
		}
		fresh, e := s.makeGitPlan(ctx, view, Change{Command: p.Command, WorkspaceID: p.Plan.WorkspaceID, Arguments: p.Arguments, RequestID: p.RequestID, RequestDigest: p.Digest}, &p)
		if e != nil {
			return e
		}
		if gitFingerprint(fresh) != gitFingerprint(p) {
			return domain.Fail("PLAN_STALE", "Git observations or the saved plan changed. Review a fresh plan.")
		}
		for _, b := range batches {
			if b.State != "running" && b.State != "interrupted" {
				continue
			}
			for _, a := range b.Plan.Targets {
				for _, t := range p.Targets {
					if a.Repository.ID == t.Repository.ID || (b.Plan.Root == p.Root && a.Path == t.Path) {
						return domain.Fail("STATE_LOCKED", "A selected repository already has running or interrupted Git work.")
					}
				}
			}
		}
		batch = GitBatch{Format: "warigari.git-batch", Version: 1, ID: gitOperationID(p.Plan.ID), DeviceID: p.Plan.DeviceID, Plan: p, RequestID: requestID, Digest: digest, State: "running", Started: time.Now().UTC().Format(time.RFC3339Nano), Items: []GitItem{}}
		for _, t := range p.Targets {
			batch.Items = append(batch.Items, GitItem{EntityID: t.Repository.ID, State: "pending"})
		}
		if e = s.saveGit(root, batch); e != nil {
			return e
		}
		created = true
		return nil
	})
	if e != nil || !created {
		return batch, e
	}
	return s.runGitBatch(ctx, batch)
}

var gitOperationPattern = regexp.MustCompile(`^op_[0-9a-f-]{36}$`)

func (s *Store) batchLock(id string) *flock.Flock {
	return flock.New(filepath.Join(s.Directory, "git-operations", id+".lock"), flock.SetPermissions(0600))
}

type gitJournalEvidence struct {
	stamp  string
	digest [32]byte
}

func (s *Store) readGitBatch(root *os.Root, id string) (GitBatch, error) {
	var current GitBatch
	missing := domain.Fail("RESOURCE_NOT_FOUND", "The Git operation was not found.")
	if root == nil {
		return current, missing
	}
	entries, err := list(root, "git-operations")
	if errors.Is(err, os.ErrNotExist) {
		return current, missing
	}
	if err != nil {
		return current, err
	}
	s.gitValidationMu.Lock()
	defer s.gitValidationMu.Unlock()
	validated := make(map[string]gitJournalEvidence, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if !operationFile.MatchString(name) {
			continue
		}
		operationID := strings.TrimSuffix(name, ".json")
		relative := "git-operations/" + name
		previous, known := s.gitValidated[operationID]
		var evidence gitJournalEvidence
		if operationID != id {
			info, err := entry.Info()
			if err != nil {
				return GitBatch{}, err
			}
			if info.Mode().IsRegular() && info.Size() <= domain.MaxDocumentBytes {
				evidence.stamp = historyJournalStamp(root, relative, info)
			}
			// The stamp includes native identity and change time. If unavailable,
			// keep checking the historical file's bytes on every checkpoint.
			if known && evidence.stamp != "" && evidence.stamp == previous.stamp {
				validated[operationID] = previous
				continue
			}
		}
		raw, err := read(root, relative)
		if err != nil {
			return GitBatch{}, err
		}
		evidence.digest = sha256.Sum256(raw)
		if operationID != id && known && previous.digest == evidence.digest {
			validated[operationID] = evidence
			continue
		}
		batch, err := s.decodeGitBatch(raw, operationID)
		if err != nil {
			return GitBatch{}, err
		}
		validated[operationID] = evidence
		if operationID == id {
			current = batch
		}
	}
	s.gitValidated = validated
	if current.ID == "" {
		return current, missing
	}
	return current, nil
}

func (s *Store) gitCancellationRequested(ctx context.Context, id string) (bool, error) {
	name := id + ".json"
	if !operationFile.MatchString(name) {
		return false, domain.Fail("SCHEMA_INVALID", "Invalid Git operation identity.")
	}
	var raw []byte
	err := s.locked(ctx, false, func(root *os.Root) error {
		if root == nil {
			return domain.Fail("RESOURCE_NOT_FOUND", "The Git operation was not found.")
		}
		info, err := root.Lstat("git-operations")
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return domain.Fail("IO_FAILED", "A private metadata directory cannot be a link.")
		}
		raw, err = read(root, "git-operations/"+name)
		return err
	})
	if err != nil {
		return false, gitJournalError(id, "read the cancellation flag", err)
	}
	current, err := s.decodeGitBatch(raw, id)
	if err != nil {
		return false, gitJournalError(id, "validate the cancellation record", err)
	}
	return current.Cancel, nil
}

func gitJournalError(id, action string, err error) error {
	problem := gitProblem(err)
	var errno syscall.Errno
	if errors.Is(err, os.ErrNotExist) {
		problem.Code = "RESOURCE_NOT_FOUND"
		problem.Message = "The Git operation record or its directory was not found."
	} else if errors.As(err, &errno) {
		problem.Message = errno.Error()
	}
	return domain.Fail(problem.Code, fmt.Sprintf("Could not %s for Git operation %s. %s", action, id, problem.Message))
}

func (s *Store) updateGit(ctx context.Context, id string, f func(*GitBatch) error) (GitBatch, error) {
	var b GitBatch
	e := s.locked(ctx, true, func(root *os.Root) error {
		var e error
		b, e = s.readGitBatch(root, id)
		if e != nil {
			return e
		}
		if e = f(&b); e != nil {
			return e
		}
		return s.saveGit(root, b)
	})
	return b, e
}

func gitBatchOutcome(items []GitItem) string {
	succeeded := 0
	failed := false
	for _, item := range items {
		switch item.State {
		case "succeeded":
			succeeded++
		case "failed":
			failed = true
		case "cancelled":
		default:
			return "interrupted"
		}
	}
	switch {
	case succeeded == len(items):
		return "succeeded"
	case succeeded > 0:
		return "partially-succeeded"
	case failed:
		return "failed"
	default:
		return "cancelled"
	}
}

func (s *Store) runGitBatch(ctx context.Context, b GitBatch) (GitBatch, error) {
	lock := s.batchLock(b.ID)
	ok, e := lock.TryLock()
	if e != nil || !ok {
		return b, domain.Fail("STATE_LOCKED", "This Git operation is already being executed.")
	}
	defer lock.Close()
	// Cancellation can win between publishing the batch and acquiring its lease.
	id := b.ID
	e = s.locked(context.Background(), false, func(root *os.Root) error {
		var e error
		b, e = s.readGitBatch(root, b.ID)
		return e
	})
	if e != nil {
		return b, gitJournalError(id, "read the operation record before execution", e)
	}
	if b.State != "running" {
		return b, nil
	}
	// Running evidence after a lost process is never automatically replayed.
	for _, item := range b.Items {
		if item.State == "running" {
			return b, domain.Fail("INTERRUPTED", "Inspect this interrupted Git operation; retry selected items explicitly.")
		}
	}
	return s.executeGitBatch(ctx, b, func(ctx context.Context) (bool, error) {
		return s.gitCancellationRequested(ctx, b.ID)
	})
}

func (s *Store) executeGitBatch(ctx context.Context, b GitBatch, checkCancellation func(context.Context) (bool, error)) (GitBatch, error) {
	workCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	watchCtx, stopWatching := context.WithCancel(workCtx)
	watchDone := make(chan struct{})
	explicitStop := domain.Fail("CANCELLED", "This Git operation was explicitly stopped.")
	go func() {
		defer close(watchDone)
		watchOperationCancellation(watchCtx, cancel, checkCancellation, explicitStop)
	}()
	concurrency := 4
	if v, ok := b.Plan.Arguments["concurrency"].(float64); ok {
		concurrency = int(v)
	}
	if v, ok := b.Plan.Arguments["concurrency"].(int); ok {
		concurrency = v
	}
	if concurrency < 1 || concurrency > 16 {
		concurrency = 4
	}
	jobs := make(chan int)
	// If an item result could not be recorded, retain it for the final write.
	// Every worker owns a distinct index and finalization waits for all workers.
	unrecorded := make([]*GitItem, len(b.Items))
	var workers sync.WaitGroup
	for worker := 0; worker < concurrency; worker++ {
		workers.Go(func() {
			for i := range jobs {
				if workCtx.Err() != nil {
					continue
				}
				admitted, err := s.updateGit(context.Background(), b.ID, func(v *GitBatch) error {
					if v.Cancel {
						cancel(explicitStop)
					}
					if workCtx.Err() != nil {
						return context.Cause(workCtx)
					}
					v.Items[i].State = "running"
					return nil
				})
				if err != nil {
					cancel(gitJournalError(b.ID, "record the start of a selected item", err))
					continue
				}
				item := s.runGitItem(workCtx, admitted, i)
				_, err = s.updateGit(context.Background(), b.ID, func(v *GitBatch) error {
					v.Items[i] = gitItemResult(item, v.Cancel, context.Cause(workCtx))
					return nil
				})
				if err != nil {
					unrecorded[i] = &item
					cancel(gitJournalError(b.ID, "record the result of a selected item", err))
				}
			}
		})
	}
	for i, item := range b.Items {
		if item.State == "pending" {
			jobs <- i
		}
	}
	close(jobs)
	workers.Wait()
	stopWatching()
	<-watchDone

	cause := context.Cause(workCtx)
	result, err := s.updateGit(context.Background(), b.ID, func(v *GitBatch) error {
		for i, item := range v.Items {
			switch {
			case item.State == "running" && unrecorded[i] != nil:
				v.Items[i] = gitItemResult(*unrecorded[i], v.Cancel, cause)
			case item.State == "running":
				// A start record may be visible even if saving it returned an error.
				item.State = "interrupted"
				item.Error = gitBatchStopProblem(cause)
				v.Items[i] = item
			case item.State == "pending":
				item.State = "failed"
				item.Error = gitBatchStopProblem(cause)
				if v.Cancel || item.Error.Code == "CANCELLED" {
					item.State = "cancelled"
					item.Error = gitProblem(explicitStop)
				}
				v.Items[i] = item
			}
		}
		now := time.Now().UTC().Format(time.RFC3339Nano)
		v.Finished = &now
		v.State = gitBatchOutcome(v.Items)
		return nil
	})
	if err != nil {
		journalErr := gitJournalError(b.ID, "finalize the operation record", err)
		if cause != nil {
			problem := gitProblem(journalErr)
			return b, domain.Fail(problem.Code, gitBatchStopProblem(cause).Message+" "+problem.Message)
		}
		return b, journalErr
	}
	return result, nil
}

func gitBatchStopProblem(cause error) *domain.Diagnostic {
	if cause == nil || errors.Is(cause, context.Canceled) || errors.Is(cause, context.DeadlineExceeded) {
		return gitProblem(domain.Fail("INTERRUPTED", "The Git execution ended before the batch completed. Inspect the recorded item outcomes."))
	}
	return gitProblem(cause)
}

func gitItemResult(item GitItem, requested bool, cause error) GitItem {
	if item.State != "cancelled" {
		return item
	}
	problem := gitBatchStopProblem(cause)
	if requested || problem.Code == "CANCELLED" {
		return item
	}
	item.State = "interrupted"
	if cause == nil {
		// A subprocess deadline can elapse while the batch context is still live.
		item.Error.Code = "INTERRUPTED"
	} else {
		item.Error = problem
	}
	return item
}

func (s *Store) runGitItem(ctx context.Context, b GitBatch, i int) GitItem {
	t := b.Plan.Targets[i]
	item := GitItem{EntityID: t.Repository.ID, State: "failed"}
	fail := func(e error) GitItem {
		item.Error = gitProblem(e)
		if item.Error.Code == "CANCELLED" {
			item.State = "cancelled"
		}
		return item
	}
	if t.Error != nil {
		item.Error = t.Error
		return item
	}
	root, e := os.OpenRoot(b.Plan.Root)
	if e != nil {
		return fail(e)
	}
	defer root.Close()
	id, e := fileops.ID(root, ".")
	if e != nil || id != b.Plan.RootIdentity {
		return fail(domain.Fail("PLAN_STALE", "The workspace root identity changed."))
	}
	if b.Plan.Command == "repo.clone" {
		return s.cloneGitItem(ctx, root, b, i)
	}
	var observed discovery.Candidate
	before, e := s.inspectGitCheckout(ctx, root, t, nil, &observed)
	if e != nil {
		return fail(e)
	}
	if before.Head != t.Status.Head || domain.Hash(before.Branch) != domain.Hash(t.Status.Branch) || domain.Hash(before.Upstream) != domain.Hash(t.Status.Upstream) {
		return fail(domain.Fail("PLAN_STALE", "HEAD or upstream changed before this selected item ran."))
	}
	directory := filepath.Join(root.Name(), filepath.FromSlash(t.Path))
	verb := strings.TrimPrefix(b.Plan.Command, "repo.")
	var st gitclient.Status
	remotes := checkoutRemotes(observed)
	if (t.Route != nil) != (len(remotes) != 0) {
		return fail(domain.Fail("PLAN_STALE", "Checkout configuration changed before this selected item ran."))
	}
	if t.Route != nil {
		st, e = s.gitClient().WorkWithCheckoutRoute(ctx, directory, verb, before, *t.Route, remotes, gitremote.Key(t.Repository.GitHub, t.GitLab))
	} else {
		st, e = s.gitClient().Work(ctx, directory, verb, before)
	}
	item.Status = &st
	if e != nil {
		return fail(e)
	}
	item.State = "succeeded"
	st = s.cacheGitResult(st, t.Identity)
	return item
}

func checkoutRemotes(candidate discovery.Candidate) map[string]string {
	github, gitlab := candidate.RemoteChoices(), candidate.GitLabChoices()
	remotes := make(map[string]string, len(github)+len(gitlab))
	for _, remote := range github {
		remotes[remote.Name] = gitremote.Key(&remote.Repository, "")
	}
	for _, remote := range gitlab {
		remotes[remote.Name] = gitremote.Key(nil, remote.Project)
	}
	return remotes
}

const cloneStages = ".warigari/clones"

func cloneStagePath(operationID, repositoryID string) string {
	// Git for Windows limits the length of the absolute Git directory even with core.longpaths.
	digest := strings.TrimPrefix(domain.Digest([]byte(operationID+"/"+repositoryID)), "sha256:")
	return cloneStages + "/" + digest[:32]
}

func (s *Store) cloneGitItem(ctx context.Context, root *os.Root, b GitBatch, index int) GitItem {
	t := b.Plan.Targets[index]
	item := GitItem{EntityID: t.Repository.ID, State: "failed"}
	fail := func(e error) GitItem {
		item.Error = gitProblem(e)
		if item.Error.Code == "CANCELLED" {
			item.State = "cancelled"
		}
		return item
	}
	if e := s.internalDirectory(root, cloneStages); e != nil {
		return fail(e)
	}
	stage := cloneStagePath(b.ID, t.Repository.ID)
	if e := root.Mkdir(filepath.FromSlash(stage), 0700); e != nil {
		return fail(e)
	}
	identity, e := fileops.ID(root, stage)
	if e != nil {
		return fail(e)
	}
	item.StageIdentity = identity
	if _, e = s.updateGit(ctx, b.ID, func(v *GitBatch) error { v.Items[index].StageIdentity = identity; return nil }); e != nil {
		return fail(e)
	}
	url := gitremote.CloneURL(t.Repository.GitHub, t.GitLab, argString(b.Plan.Arguments, "transport"))
	if url == "" {
		return fail(domain.Fail("GIT_STRUCTURE_UNSUPPORTED", "The Git clone source is unavailable."))
	}
	directory := filepath.Join(root.Name(), filepath.FromSlash(stage))
	revision := argString(b.Plan.Arguments, "checkoutRevision")
	upstream := argString(b.Plan.Arguments, "expectedUpstream")
	var upstreamURL string
	if upstream != "" {
		upstreamURL = gitremote.ProjectURL(gitremote.ParseKey(upstream), argString(b.Plan.Arguments, "transport"))
		if !restoreCommit.MatchString(revision) || upstreamURL == "" {
			return fail(domain.Fail("PLAN_STALE", "The reviewed upstream or commit cannot be fetched."))
		}
	}
	var shared bool
	if b.Plan.Offline {
		seed, ok := ctx.Value(offlineSeedKey{}).(string)
		if !ok || seed == "" {
			return fail(offlineInvalid())
		}
		shared, e = s.copyProfileObjects(ctx, root, stage, identity, seed, url, revision)
		if e == nil && !shared {
			return fail(domain.Fail("GIT_FAILED", "Could not stage verified offline objects."))
		}
	} else {
		shared, e = s.stageSharedProfileObjects(ctx, root, stage, identity, b, t, url, upstreamURL, revision)
	}
	if e != nil {
		return fail(e)
	}
	cancelled := domain.Fail("CANCELLED", "The clone was cancelled before placement. The staged files were preserved.")
	if ctx.Err() != nil {
		return fail(cancelled)
	}
	arguments := []string{"clone", "--no-hardlinks", "--no-local", "--no-recurse-submodules", "--template="}
	branch := argString(b.Plan.Arguments, "branch")
	if revision != "" {
		arguments = append(arguments, "--no-checkout")
	} else if branch != "" {
		arguments = append(arguments, "--branch="+branch)
	}
	if !shared {
		if _, e = s.gitClient().Git(ctx, directory, append(arguments, "--", url, ".")...); e != nil {
			return fail(e)
		}
		if upstreamURL != "" {
			if _, e = s.gitClient().Git(ctx, directory, "fetch", "--no-tags", "--no-recurse-submodules", "--", upstreamURL, revision); e != nil {
				return fail(e)
			}
		}
		if total, ok := ctx.Value(setupPackKey{}).(*syncatomic.Int64); ok {
			total.Add(measurePacks(filepath.Join(directory, ".git", "objects", "pack")))
		}
		if traffic, ok := ctx.Value(profileTrafficKey{}).(*profileTraffic); ok {
			traffic.PackBytes += measurePacks(filepath.Join(directory, ".git", "objects", "pack"))
		}
	}
	if revision != "" {
		if e = s.checkoutRestoreRevision(ctx, directory, revision); e != nil {
			return fail(e)
		}
	}
	if err := s.verifyCloneBranch(ctx, directory, branch); err != nil {
		return fail(err)
	}
	observed, e := discovery.Observe(ctx, root, stage)
	if ctx.Err() != nil {
		return fail(cancelled)
	}
	if e != nil || !observedRemoteMatches(observed, t.Repository, t.GitLab) {
		return fail(domain.Fail("BINDING_AMBIGUOUS", "The staged clone identity could not be verified; it was preserved in reserved storage."))
	}
	e = s.locked(ctx, true, func(data *os.Root) error {
		current, e := s.readGitBatchFile(data, b.ID)
		if e != nil {
			return e
		}
		if current.Cancel || ctx.Err() != nil {
			return cancelled
		}
		view, e := s.load(data, true)
		if e != nil {
			return e
		}
		w, local := view.Snapshot.Find(b.Plan.Plan.WorkspaceID)
		if w == nil || local == nil || local.Root != b.Plan.Root {
			return domain.Fail("PLAN_STALE", "Workspace settings changed during clone.")
		}
		if view.Snapshot.CatalogRevision() != b.Plan.Plan.CatalogRevision && editRepo(w, t.Repository.ID) == nil { // Another item in this same batch may already have committed.
			known := false
			for _, r := range w.Repositories {
				for _, expected := range b.Plan.Targets {
					if r.ID == expected.Repository.ID {
						known = true
					}
				}
			}
			if !known {
				return domain.Fail("PLAN_STALE", "Catalog changed during clone.")
			}
		}
		alternate := argString(b.Plan.Arguments, "alternateName") != ""
		if !alternate && binding(local, t.Repository.ID) != nil {
			return domain.Fail("PATH_CONFLICT", "A binding appeared during cloning.")
		}
		if err := checkRegisteredCloneSource(data, w, b.Plan, t); err != nil {
			return err
		}
		if argString(b.Plan.Arguments, "gitlab") != "" && editRepo(w, t.Repository.ID) != nil {
			return domain.Fail("PLAN_STALE", "The new GitLab placement appeared during the clone.")
		}
		if editRepo(w, t.Repository.ID) == nil {
			w.Repositories = append(w.Repositories, cloneDraftRepository(b.Plan, t))
		}
		if e = s.Validator.CheckTyped("catalog", view.Snapshot.Catalog, nil); e != nil {
			return e
		}
		desired := domain.WorkspacePaths(*w)
		if pinnedClonePath(b.Plan.Arguments, desired[t.Repository.ID]) != t.Path {
			return domain.Fail("PLAN_STALE", "The catalog clone destination changed.")
		}
		if alternate {
			if e := alternateCloneAvailable(local, desired, t.Path); e != nil {
				return e
			}
		}
		if e = s.publishClone(ctx, data, root, current, index, &item, local, cloneCategoryPaths(w, desired), stage); e != nil {
			return e
		}
		return s.bindCloned(data, view, b, t, item)
	})
	if e != nil {
		return fail(e)
	}
	item.Published = true
	now := time.Now().UTC().Format(time.RFC3339Nano)
	st, _ := s.gitClient().Status(ctx, filepath.Join(root.Name(), filepath.FromSlash(t.Path)), t.Repository.ID, &now)
	if argString(b.Plan.Arguments, "alternateName") == "" {
		st = s.cacheGitResult(st, identity)
	}
	item.Status = &st
	item.State = "succeeded"
	return item
}
func (s *Store) bindCloned(data *os.Root, view View, b GitBatch, t GitTarget, item GitItem) error {
	if argString(b.Plan.Arguments, "alternateName") != "" {
		return nil
	}
	target := domain.Clone(view.Snapshot)
	w, local := target.Find(b.Plan.Plan.WorkspaceID)
	if w == nil || local == nil || local.Root != b.Plan.Root {
		return domain.Fail("PLAN_STALE", "Clone metadata root changed.")
	}
	if editRepo(w, t.Repository.ID) == nil {
		w.Repositories = append(w.Repositories, cloneDraftRepository(b.Plan, t))
	}
	if old := binding(local, t.Repository.ID); old != nil {
		if old.ActualPath == t.Path && matchesNativeDirectoryIdentity(old, item.StageIdentity) {
			return nil
		}
		return domain.Fail("BINDING_AMBIGUOUS", "Another clone binding exists.")
	}
	if err := saveCloneGitLabMapping(data, b.Plan, t, target.Catalog.Version); err != nil {
		return err
	}
	revision := target.CatalogRevision()
	oldRevision := local.TargetRevision
	for i := range local.Bindings {
		if local.Bindings[i].AppliedRevision != nil && oldRevision != nil && *local.Bindings[i].AppliedRevision == *oldRevision {
			local.Bindings[i].AppliedRevision = &revision
		}
	}
	if err := bindCloneParents(local, cloneCategoryPaths(w, domain.WorkspacePaths(*w)), t, item.ParentStageIdentities, revision); err != nil {
		return err
	}
	hash := domain.Digest([]byte(item.StageIdentity))
	local.Bindings = append(local.Bindings, domain.Binding{EntityID: t.Repository.ID, Kind: "repository", ActualPath: t.Path, DirectoryIdentity: &hash, AppliedRevision: &revision})
	local.TargetRevision = &revision
	target.Refresh()
	if e := s.compactReceiptHistory(data, &target); e != nil {
		return e
	}
	return s.commit(data, view, target)
}

type gitCache struct {
	Format   string           `json:"format"`
	Version  int              `json:"schemaVersion"`
	Identity string           `json:"identity"`
	Status   gitclient.Status `json:"status"`
}

func readGitCache(root *os.Root, id string) ([]byte, error) {
	if root == nil {
		return nil, nil
	}
	raw, err := read(root, "git-status/"+id+".json")
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return raw, err
}

func (s *Store) matchingGitStatus(raw []byte, id, identity string) (*gitclient.Status, error) {
	if raw == nil {
		return nil, nil
	}
	if err := s.checkDocument("git-cache", raw); err != nil {
		return nil, err
	}
	var cache gitCache
	_ = json.Unmarshal(raw, &cache)
	if cache.Status.RepositoryID != id {
		return nil, domain.Fail("SCHEMA_INVALID", "Cached repository ID mismatches its file.")
	}
	if cache.Identity != identity {
		return nil, nil
	}
	return &cache.Status, nil
}

func (s *Store) writeGitStatus(root *os.Root, status gitclient.Status, identity string) error {
	if err := directory(root, "git-status"); err != nil {
		return err
	}
	raw, _ := domain.Encode(gitCache{"warigari.git-cache", 1, identity, status})
	if err := s.checkDocument("git-cache", raw); err != nil {
		return err
	}
	return atomic(root, "git-status/"+status.RepositoryID+".json", raw)
}

func (s *Store) cacheGitResult(status gitclient.Status, identity string) gitclient.Status {
	err := s.locked(context.Background(), true, func(root *os.Root) error {
		return s.writeGitStatus(root, status, identity)
	})
	if err == nil {
		return status
	}
	// The operation already took effect. Only the cached observation failed.
	const message = "The repository status cache could not be saved."
	if status.State == "fresh" {
		status.State = "stale"
	}
	if status.Error == nil {
		status.Error = &domain.Diagnostic{Code: gitProblem(err).Code, Message: message}
	} else {
		status.Error = &domain.Diagnostic{Code: status.Error.Code, Message: status.Error.Message + " " + message}
	}
	return status
}

func (s *Store) publishGitObservation(ctx context.Context, status gitclient.Status, identity string, observedCache []byte) (gitclient.Status, error) {
	err := s.locked(ctx, true, func(root *os.Root) error {
		current, err := readGitCache(root, status.RepositoryID)
		if err != nil {
			return err
		}
		if (current == nil) == (observedCache == nil) && bytes.Equal(current, observedCache) {
			return s.writeGitStatus(root, status, identity)
		}
		latest, err := s.matchingGitStatus(current, status.RepositoryID, identity)
		if err != nil {
			return err
		}
		if latest == nil {
			return domain.Fail("PLAN_STALE", "The cached repository binding changed during status inspection.")
		}
		status = *latest
		return nil
	})
	return status, err
}
func (s *Store) GitStatus(ctx context.Context, workspace string, ids []string, all, cached bool) (map[string]any, error) {
	view, e := s.Load(ctx)
	if e != nil {
		return nil, e
	}
	w, local := view.Snapshot.Find(workspace)
	if w == nil || local == nil {
		return nil, domain.Fail("RESOURCE_NOT_FOUND", "Select an explicit configured workspace.")
	}
	if len(ids) > 128 {
		return nil, domain.Fail("INVALID_ARGUMENT", "Select at most 128 repositories.")
	}
	wholeWorkspace := all || len(ids) == 0
	var selected map[string]bool
	if wholeWorkspace {
		selected = make(map[string]bool, len(ids))
		for _, id := range ids {
			selected[id] = true
		}
		ids = append(make([]string, 0, len(w.Repositories)), ids...)
	}
	repositories := make(map[string]*domain.Repository, len(w.Repositories))
	for i := range w.Repositories {
		repository := &w.Repositories[i]
		repositories[repository.ID] = repository
		if wholeWorkspace && !selected[repository.ID] {
			ids = append(ids, repository.ID)
		}
	}
	for _, id := range ids {
		if repositories[id] == nil {
			return nil, domain.Fail("RESOURCE_NOT_FOUND", "A selected repository is outside this workspace.")
		}
	}
	bindings := make(map[string]*domain.Binding, len(local.Bindings))
	for i := range local.Bindings {
		b := &local.Bindings[i]
		bindings[b.EntityID] = b
	}
	root, e := os.OpenRoot(local.Root)
	if e != nil {
		return nil, e
	}
	defer root.Close()

	type statusJob struct {
		index         int
		id            string
		repository    domain.Repository
		gitlab        string
		path          string
		identity      string
		observedCache []byte
		previous      *gitclient.Status
		result        gitclient.Status
		needsPublish  bool
	}

	rows := make([]gitclient.Status, len(ids))
	jobs := make([]*statusJob, 0, len(ids))
	for i, id := range ids {
		if ctx.Err() != nil {
			return nil, domain.Fail("CANCELLED", "Repository status inspection was cancelled.")
		}
		rows[i] = gitclient.Unknown(id, domain.Fail("BINDING_AMBIGUOUS", "A verified local binding is required."))
		b := bindings[id]
		if b != nil && b.DirectoryIdentity != nil && !b.Orphaned {
			identity, err := fileops.ID(root, b.ActualPath)
			if err == nil && matchesNativeDirectoryIdentity(b, identity) {
				jobs = append(jobs, &statusJob{
					index:      i,
					id:         id,
					repository: *repositories[id],
					path:       b.ActualPath,
					identity:   identity,
				})
			}
		}
	}

	if len(jobs) > 0 {
		// Read all existing cache files under a single shared store lock.
		if err := s.locked(ctx, false, func(data *os.Root) error {
			for _, job := range jobs {
				raw, err := readGitCache(data, job.id)
				if err != nil {
					return err
				}
				job.gitlab, err = gitLabForRepository(data, job.repository)
				if err != nil {
					return err
				}
				job.observedCache = raw
			}
			return nil
		}); err != nil {
			return nil, err
		}
		for _, job := range jobs {
			previous, err := s.matchingGitStatus(job.observedCache, job.id, job.identity)
			if err != nil {
				return nil, err
			}
			job.previous = previous
		}
		if cached {
			for _, job := range jobs {
				if job.previous != nil {
					st := *job.previous
					st.State = "stale"
					rows[job.index] = st
				}
			}
		} else {
			workers := min(4, len(jobs))
			workCh := make(chan *statusJob, len(jobs))
			for _, job := range jobs {
				workCh <- job
			}
			close(workCh)
			var wg sync.WaitGroup
			for wIndex := 0; wIndex < workers; wIndex++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for job := range workCh {
						if ctx.Err() != nil {
							continue
						}
						t := GitTarget{Repository: job.repository, GitLab: job.gitlab, Path: job.path, Identity: job.identity}
						st, err := s.gitSafe(ctx, root, t)
						if err != nil && st.RepositoryID == "" {
							st = gitclient.Unknown(job.id, err)
						}
						if err == nil && job.previous != nil && job.previous.FetchedAt != nil &&
							st.Remote == job.previous.Remote && st.MergeRef == job.previous.MergeRef &&
							st.Upstream != nil && job.previous.Upstream != nil && *st.Upstream == *job.previous.Upstream {
							st = st.WithFetchTime(job.previous.FetchedAt)
						}
						if err != nil && job.previous != nil && st.State == "unavailable" && st.Head == "" {
							st = *job.previous
							st.State = "stale"
							st.Error = gitProblem(err)
						}
						job.result = st
						job.needsPublish = true
					}
				}()
			}
			wg.Wait()
			if ctx.Err() != nil {
				return nil, domain.Fail("CANCELLED", "Repository status inspection was cancelled.")
			}
			// Batch-publish all observations under a single exclusive store lock.
			if err := s.locked(ctx, true, func(data *os.Root) error {
				for _, job := range jobs {
					if !job.needsPublish {
						continue
					}
					current, err := readGitCache(data, job.id)
					if err != nil {
						return err
					}
					if (current == nil) == (job.observedCache == nil) && bytes.Equal(current, job.observedCache) {
						if err := s.writeGitStatus(data, job.result, job.identity); err != nil {
							return err
						}
						rows[job.index] = job.result
						continue
					}
					latest, err := s.matchingGitStatus(current, job.id, job.identity)
					if err != nil {
						return err
					}
					if latest == nil {
						return domain.Fail("PLAN_STALE", "The cached repository binding changed during status inspection.")
					}
					rows[job.index] = *latest
				}
				return nil
			}); err != nil {
				return nil, err
			}
		}
	}

	incoming, outgoing, known := 0, 0, 0
	for _, st := range rows {
		if st.Incoming != nil && st.Outgoing != nil {
			incoming += *st.Incoming
			outgoing += *st.Outgoing
			known++
		}
	}
	return map[string]any{"workspaceId": workspace, "repositories": rows, "totals": map[string]any{"repositoryCount": len(rows), "knownCount": known, "unknownCount": len(rows) - known, "incomingKnown": incoming, "outgoingKnown": outgoing}}, nil
}
func (s *Store) GitOperations(ctx context.Context, id, action string) ([]GitBatch, error) {
	result := []GitBatch{}
	e := s.locked(ctx, action != "list" && action != "show", func(root *os.Root) error {
		batches, e := s.gitBatches(root)
		if e != nil {
			return e
		}
		for _, b := range batches {
			if id != "" && b.ID != id {
				continue
			}
			if action == "list" || action == "show" {
				if err := s.observeGitBatch(root, &b); err != nil {
					return err
				}
				result = append(result, b)
				continue
			}
			if action == "cancel" && (b.State == "running" || b.State == "interrupted") {
				b.Cancel = true
				lock := s.batchLock(b.ID)
				ok, e := lock.TryLock()
				if e != nil {
					return e
				}
				if ok {
					for i := range b.Items {
						if b.Items[i].State == "running" || b.Items[i].State == "pending" {
							b.Items[i].State = "interrupted"
							b.Items[i].Error = gitProblem(domain.Fail("INTERRUPTED", "The process ended with an uncertain outcome. Inspect before retrying."))
						}
					}
					b.State = "cancelled"
					now := time.Now().UTC().Format(time.RFC3339Nano)
					b.Finished = &now
					_ = lock.Close()
				}
				if _, e = s.reconcileClone(root, &b); e != nil {
					return e
				}
				if e = s.saveGit(root, b); e != nil {
					return e
				}
			}
			if b.State == "running" {
				lock := s.batchLock(b.ID)
				ok, _ := lock.TryLock()
				if ok {
					b.State = "interrupted"
					_ = lock.Close()
				}
			}
			result = append(result, b)
		}
		return nil
	})
	return result, e
}

// observeGitBatch reconciles only already-published work while holding the
// store lock. It never starts Git transport or replays an interrupted item.
func (s *Store) observeGitBatch(root *os.Root, batch *GitBatch) error {
	lock := s.batchLock(batch.ID)
	ok, err := lock.TryLock()
	if err != nil || !ok {
		return err
	}
	defer lock.Close()
	changed, err := s.reconcileClone(root, batch)
	if err != nil {
		return err
	}
	if state := gitBatchOutcome(batch.Items); state != "interrupted" && (batch.State != state || batch.Finished == nil) {
		batch.State = state
		if batch.Finished == nil {
			now := time.Now().UTC().Format(time.RFC3339Nano)
			batch.Finished = &now
		}
		changed = true
	}
	if changed {
		if err := s.saveGit(root, *batch); err != nil {
			return err
		}
	}
	if batch.State == "running" {
		batch.State = "interrupted"
	}
	return nil
}
func (s *Store) reconcileClone(data *os.Root, b *GitBatch) (bool, error) {
	if b.Plan.Command != "repo.clone" {
		return false, nil
	}
	needsReconciliation := false
	for _, item := range b.Items {
		needsReconciliation = needsReconciliation || (item.StageIdentity != "" && !item.Published)
	}
	if !needsReconciliation {
		return false, nil
	}
	root, e := openGitCloneRoot(*b)
	if e != nil {
		return false, e
	}
	if root == nil {
		return false, nil
	}
	defer root.Close()
	rootID, e := fileops.ID(root, ".")
	if e != nil || rootID != b.Plan.RootIdentity {
		return false, domain.Fail("PLAN_STALE", "The original clone workspace root is unavailable.")
	}
	changed := false
	for i, item := range b.Items {
		if item.StageIdentity == "" || item.Published {
			continue
		}
		t := b.Plan.Targets[i]
		actual, e := fileops.ID(root, t.Path)
		if e != nil {
			continue
		}
		stage := cloneStagePath(b.ID, t.Repository.ID)
		if folders := cloneParentSuffix(t, item.ParentStageIdentities); len(folders) > 0 {
			if stagedID, err := fileops.ID(root, wrappedClonePath(stage, folders[0], t.Path)); err == nil && stagedID == item.StageIdentity {
				continue
			}
		}
		stageID, stageErr := fileops.ID(root, stage)
		if stageErr != nil || stageID != item.StageIdentity {
			// Older operations staged each repository under its full operation ID.
			stageID, stageErr = fileops.ID(root, cloneStages+"/"+b.ID+"/"+t.Repository.ID)
		}
		if stageErr == nil && stageID == item.StageIdentity {
			continue
		}
		if actual != item.StageIdentity {
			return false, domain.Fail("PATH_CONFLICT", "The clone destination is occupied by another directory; staged data was preserved.")
		}
		observed, e := discovery.Observe(context.Background(), root, t.Path)
		if e != nil || !observedRemoteMatches(observed, t.Repository, t.GitLab) {
			return false, domain.Fail("BINDING_AMBIGUOUS", "The interrupted published clone cannot be verified.")
		}
		if revision := argString(b.Plan.Arguments, "checkoutRevision"); revision != "" {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			err := s.verifyRestoredRevision(ctx, filepath.Join(root.Name(), filepath.FromSlash(t.Path)), revision)
			cancel()
			if err != nil {
				return false, err
			}
		}
		if branch := argString(b.Plan.Arguments, "branch"); branch != "" {
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			err := s.verifyCloneBranch(ctx, filepath.Join(root.Name(), filepath.FromSlash(t.Path)), branch)
			cancel()
			if err != nil {
				return false, err
			}
		}
		view, e := s.loadBase(data, true)
		if e != nil {
			return false, e
		}
		workspace, _ := view.Snapshot.Find(b.Plan.Plan.WorkspaceID)
		if e = checkRegisteredCloneSource(data, workspace, b.Plan, t); e != nil {
			return false, e
		}
		if e = verifyPublishedCloneParents(root, t, item.ParentStageIdentities); e != nil {
			return false, e
		}
		if e = s.bindCloned(data, view, *b, t, item); e != nil {
			return false, e
		}
		b.Items[i].Published = true
		b.Items[i].State = "succeeded"
		b.Items[i].Error = nil
		changed = true
	}
	return changed, nil
}
func (s *Store) GitRetry(ctx context.Context, id string, ids []string, request, digest string, persist bool) (GitPlan, error) {
	batches, e := s.GitOperations(ctx, id, "show")
	if e != nil {
		return GitPlan{}, e
	}
	if len(batches) != 1 {
		return GitPlan{}, domain.Fail("RESOURCE_NOT_FOUND", "The Git operation was not found.")
	}
	b := batches[0]
	if b.Plan.Offline {
		return GitPlan{}, domain.Fail("PLAN_BLOCKED", "Use transfer resume with the original package.")
	}
	if b.State == "running" || b.State == "interrupted" {
		return GitPlan{}, domain.Fail("STATE_LOCKED", "Stop the original operation before planning an explicit retry.")
	}
	if len(ids) == 0 {
		return GitPlan{}, domain.Fail("INVALID_ARGUMENT", "Select failed, cancelled, or interrupted repository IDs explicitly.")
	}
	for _, id := range ids {
		allowed := false
		for _, item := range b.Items {
			if item.EntityID == id && item.State != "succeeded" {
				allowed = true
			}
		}
		if !allowed {
			return GitPlan{}, domain.Fail("INVALID_ARGUMENT", "Retry cannot include successful or unselected items.")
		}
	}
	args := map[string]any{"repositoryIds": ids}
	if argString(b.Plan.Arguments, "checkoutRevision") != "" || argString(b.Plan.Arguments, "expectedRemote") != "" ||
		argString(b.Plan.Arguments, "branch") != "" {
		args = domain.Clone(b.Plan.Arguments)
	}
	if len(b.Items) == 1 && (b.Plan.Arguments["github"] != nil || b.Plan.Arguments["gitlab"] != nil) {
		args = domain.Clone(b.Plan.Arguments)
	}
	if args["github"] != nil || args["gitlab"] != nil {
		var result GitPlan
		e := s.locked(ctx, persist, func(root *os.Root) error {
			if e := s.guardOperations(root); e != nil {
				return e
			}
			plans, e := s.gitPlans(root)
			if e != nil {
				return e
			}
			for _, p := range plans {
				if p.RequestID == request {
					if p.Digest != digest {
						return domain.Fail("REQUEST_ID_REUSED", "This retry ID has another body.")
					}
					result = p
					return nil
				}
			}
			view, e := s.load(root, true)
			if e != nil {
				return e
			}
			seed := domain.Clone(b.Plan)
			seed.Plan.ID = domain.ID("plan")
			seed.Plan.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
			result, e = s.makeGitPlan(ctx, view, Change{Command: b.Plan.Command, WorkspaceID: b.Plan.Plan.WorkspaceID, RequestID: request, RequestDigest: digest, Arguments: args}, &seed)
			if e != nil {
				return e
			}
			if persist {
				raw, _ := domain.Encode(result)
				return atomic(root, "git-plans/"+result.Plan.ID+".json", raw)
			}
			return nil
		})
		return result, e
	}
	return s.GitPrepare(ctx, Change{Command: b.Plan.Command, WorkspaceID: b.Plan.Plan.WorkspaceID, RequestID: request, RequestDigest: digest, Arguments: args}, persist)
}
func (s *Store) GitCancelPlan(ctx context.Context, id string) error {
	return s.locked(ctx, true, func(root *os.Root) error {
		plans, e := s.gitPlans(root)
		if e != nil {
			return e
		}
		batches, e := s.gitBatches(root)
		if e != nil {
			return e
		}
		for _, b := range batches {
			if b.Plan.Plan.ID == id {
				return domain.Fail("PLAN_BLOCKED", "This plan has execution evidence; stop the operation instead.")
			}
		}
		for _, p := range plans {
			if p.Plan.ID == id {
				p.Plan.State = "cancelled"
				raw, _ := domain.Encode(p)
				return atomic(root, "git-plans/"+id+".json", raw)
			}
		}
		return domain.Fail("RESOURCE_NOT_FOUND", "Git plan not found.")
	})
}
