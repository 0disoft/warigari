package storage

import (
	"context"
	"os"
	"slices"
	"time"

	"warigari/internal/domain"
)

type WorkspaceHealth struct {
	Locations   *LocationReport `json:"locations,omitempty"`
	WorkspaceID string          `json:"workspaceId"`
	Catalog     string          `json:"catalog"`
	Commit      *string         `json:"acceptedCommit,omitempty"`
	RootLinked  bool            `json:"rootLinked"`
	CheckedAt   string          `json:"checkedAt,omitempty"`
	Total       int             `json:"total"`
	Linked      int             `json:"linked"`
	Counts      map[string]int  `json:"counts"`
	Projects    []HealthProject `json:"projects"`
}

type HealthProject struct {
	ID      string             `json:"repositoryId"`
	Path    string             `json:"path"`
	State   string             `json:"state"`
	Next    string             `json:"next"`
	Git     *ActivityRow       `json:"recordedGit,omitempty"`
	Check   *EnvironmentCheck  `json:"check,omitempty"`
	Restore *RestoreNextAction `json:"restore,omitempty"`
}

// Recommendations never authorize a mutation. A recorded binding alone cannot prove readiness.
type healthEvidence struct {
	rootMissing, unbound, pending, vaultLocked, installable bool
}

func (p *HealthProject) recommend(e healthEvidence) {
	p.State, p.Next = "review", "resolve-conflict"
	switch {
	case e.rootMissing:
		p.State, p.Next = "restore", "connect-folder"
	case p.Restore != nil:
		switch p.Restore.Kind {
		case "choose-checkout":
			p.State, p.Next = "restore", "review-existing-checkout"
		case "preview-clone":
			p.State, p.Next = "restore", "clone"
		case "review-recovery", "wait-for-restore":
			p.Next = "review-recovery"
		}
	case e.unbound:
		p.State, p.Next = "restore", "review-restore"
	case p.Check == nil:
		switch {
		case e.pending:
			p.Next = "review-placement"
		case p.Git != nil && p.Git.Problem != "":
			p.Next = "review-git"
		case p.Git != nil && p.Git.Dirty:
			p.Next = "review-local-work"
		case p.Git != nil && p.Git.Outgoing != nil && *p.Git.Outgoing > 0:
			p.Next = "publish-local-work"
			if p.Git.Incoming != nil && *p.Git.Incoming > 0 {
				p.Next = "resolve-conflict"
			}
		case p.Git != nil && p.Git.Incoming != nil && *p.Git.Incoming > 0:
			p.Next = "review-git"
		default:
			p.State, p.Next = "unchecked", "verify"
		}
	default:
		for _, issue := range p.Check.Issues {
			switch issue {
			case "path", "identity", "checkout":
				p.Next = "review-placement"
			case "git", "commit":
				p.Next = "review-git"
			case "runtime":
				p.State, p.Next = "environment", "review-runtime"
				if e.installable {
					p.Next = "install-runtime"
				}
			case "credential":
				p.State, p.Next = "environment", "review-vault"
				if e.vaultLocked {
					p.Next = "unlock-vault"
				}
			}
			return
		}
		p.State, p.Next = "ready", "open-project"
	}
}

func (s *Store) healthView(ctx context.Context) (View, error) {
	var v View
	err := s.locked(ctx, false, func(root *os.Root) error {
		var err error
		v, err = s.loadBase(root, false)
		return err
	})
	return v, err
}

// The default path reads metadata and cached Git facts only.
func (s *Store) WorkspaceHealthReport(ctx context.Context, workspaceID string, ids, names []string, inspect bool, tools EnvironmentTools) (WorkspaceHealth, error) {
	return s.workspaceHealth(ctx, workspaceID, ids, names, inspect, false, tools)
}

func (s *Store) WorkspaceLocations(ctx context.Context, workspaceID string, ids []string) (WorkspaceHealth, error) {
	return s.workspaceHealth(ctx, workspaceID, ids, nil, false, true, EnvironmentTools{})
}

func (s *Store) workspaceHealth(ctx context.Context, workspaceID string, ids, names []string, inspect, locations bool, tools EnvironmentTools) (WorkspaceHealth, error) {
	var out WorkspaceHealth
	view, err := s.healthView(ctx)
	if err != nil {
		return out, err
	}
	w, local := view.Snapshot.Find(workspaceID)
	if w == nil {
		return out, domain.Fail("RESOURCE_NOT_FOUND", "The workspace was not found.")
	}
	if !inspect && len(names) > 0 {
		return out, domain.Fail("INVALID_ARGUMENT", "Use --inspect to check vault entry names.")
	}
	out = WorkspaceHealth{WorkspaceID: workspaceID, Catalog: "disconnected", RootLinked: local != nil && local.Root != "", Counts: map[string]int{"ready": 0, "restore": 0, "environment": 0, "review": 0, "unchecked": 0}, Projects: []HealthProject{}}
	if cfg := view.Snapshot.Local.Sync; cfg != nil {
		out.Commit = cfg.RemoteRevision
		out.Catalog = "no-baseline"
		if cfg.AcceptedRevision != nil {
			out.Catalog = "local-changes"
			if *cfg.AcceptedRevision == view.Snapshot.CatalogRevision() {
				out.Catalog = "accepted"
			}
		}
	}
	policy, err := s.policy(view)
	if err != nil {
		return out, err
	}
	omit := policy.omitted(w, local)
	paths := domain.WorkspacePaths(*w)
	if len(ids) == 0 {
		for _, repo := range w.Repositories {
			if omit[repo.ID] == "" {
				ids = append(ids, repo.ID)
			}
		}
	}
	if (inspect || locations) && len(ids) > restoreSelectionLimit {
		return out, domain.Fail("INVALID_ARGUMENT", "Select up to 512 repositories per inspection.")
	}
	out.Total = len(ids)
	bindings := bindingsByID(local)
	facts, err := s.readProjectGitFacts(ctx)
	if err != nil {
		return out, err
	}
	seen := map[string]bool{}
	repos := map[string]bool{}
	for _, repo := range w.Repositories {
		repos[repo.ID] = true
	}
	for _, id := range ids {
		if !repos[id] || seen[id] {
			return out, domain.Fail("INVALID_ARGUMENT", "Choose distinct repositories in this workspace.")
		}
		seen[id] = true
		p := HealthProject{ID: id, Path: paths[id]}
		b := bindings[id]
		bound := out.RootLinked && b != nil && !b.Orphaned && b.ActualPath != ""
		pending := false
		if bound {
			out.Linked++
			pending = recordedProjectPlacement(id, p.Path, b, local).Unapplied
			if fact, ok := facts[id]; ok && matchesNativeDirectoryIdentity(b, fact.identity) {
				row := recordedActivity(id, b.ActualPath, fact)
				p.Git = &row
			}
		}
		p.recommend(healthEvidence{rootMissing: !out.RootLinked, unbound: !bound, pending: pending})
		out.Projects = append(out.Projects, p)
	}
	if locations && !out.RootLinked {
		return out, domain.Fail("PLAN_BLOCKED", "Connect the workspace root before comparing locations.")
	}
	if (inspect || locations) && out.RootLinked && len(ids) > 0 {
		if locations {
			out.Locations, err = s.compareLocations(ctx, w, local, out.Projects)
		} else {
			err = s.inspectHealth(ctx, &out, ids, names, tools)
		}
		if err != nil {
			return out, err
		}
		latest, err := s.healthView(ctx)
		if err != nil {
			return out, err
		}
		if domain.Hash(view.Digest) != domain.Hash(latest.Digest) {
			return out, domain.Fail("PLAN_STALE", "The workspace changed during inspection. Check again.")
		}
		out.CheckedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	for _, p := range out.Projects {
		out.Counts[p.State]++
	}
	return out, nil
}

func (s *Store) inspectHealth(ctx context.Context, out *WorkspaceHealth, ids, names []string, tools EnvironmentTools) error {
	env, err := s.Environment(ctx, out.WorkspaceID, EnvironmentOptions{IDs: ids, Names: names}, tools)
	if err != nil {
		return err
	}
	checks := map[string]*EnvironmentCheck{}
	var missing []string
	for i := range env.Checks {
		check := &env.Checks[i]
		checks[check.ID] = check
		if slices.Contains(check.Issues, "checkout") {
			missing = append(missing, check.ID)
		}
	}
	next := map[string]*RestoreNextAction{}
	if len(missing) > 0 && env.Readiness.Root == "available" && env.Readiness.Tools["git"] == "available" {
		review, err := s.NextRestoreActions(ctx, out.WorkspaceID, "", missing)
		if err != nil {
			return err
		}
		for i := range review.Actions {
			a := &review.Actions[i]
			next[a.RepositoryID] = a
		}
	}
	locked := slices.ContainsFunc(env.Readiness.Credentials, func(c CredentialReadiness) bool { return c.State == "locked" })
	installable := map[string]bool{}
	for i, group := range env.Groups {
		if env.Actions[i].State == "install" {
			for _, id := range group.Projects {
				installable[id] = true
			}
		}
	}
	for i := range out.Projects {
		p := &out.Projects[i]
		p.Check, p.Restore = checks[p.ID], next[p.ID]
		p.recommend(healthEvidence{vaultLocked: locked, installable: installable[p.ID]})
	}
	return nil
}
