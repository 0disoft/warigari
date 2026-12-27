package storage

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"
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
	PolicyRevision string          `json:"policyRevision,omitempty"`
	Offline        bool            `json:"offline,omitempty"`
	Format         string          `json:"format"`
	Version        int             `json:"schemaVersion"`
	Plan           Plan            `json:"plan"`
	Command        string          `json:"command"`
	Arguments      map[string]any  `json:"arguments"`
	RequestID      string          `json:"requestId"`
	Digest         string          `json:"requestDigest"`
	Root           string          `json:"root"`
	RootIdentity   string          `json:"rootIdentity"`
	Targets        []GitTarget     `json:"targets"`
	Draft          domain.Snapshot `json:"draft"`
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
