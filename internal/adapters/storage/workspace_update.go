package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"time"
	"warigari/internal/adapters/gitclient"
	"warigari/internal/domain"
)

type UpdateRow struct {
	ID       string  `json:"repositoryId"`
	Path     string  `json:"path"`
	State    string  `json:"state"`
	Reason   string  `json:"reason,omitempty"`
	Branch   *string `json:"branch,omitempty"`
	Upstream *string `json:"upstream,omitempty"`
	Incoming *int    `json:"incoming,omitempty"`
	Outgoing *int    `json:"outgoing,omitempty"`
	Head     string  `json:"head,omitempty"`
	Target   string  `json:"target,omitempty"`
}
type WorkspaceUpdate struct {
	RetryOf     string      `json:"retryOf,omitempty"`
	Concurrency int         `json:"concurrency,omitempty"`
	ID          string      `json:"planId,omitempty"`
	Workspace   string      `json:"workspaceId"`
	State       string      `json:"state"`
	Catalog     string      `json:"catalog"`
	RemoteHead  string      `json:"remoteHead,omitempty"`
	Operations  []string    `json:"operations"`
	Projects    []UpdateRow `json:"projects"`
}
type updateGroup struct {
	IDs                 []string
	PlanID, Fingerprint string
}
type updateJournal struct {
	Retired bool          `json:"retired,omitempty"`
	Intent  *updateIntent `json:"intent,omitempty"`

	index          *updatePageIndex
	sourceDigest   string
	PolicyRevision string `json:"policyRevision,omitempty"`
	Version        int
	Report         WorkspaceUpdate
	Groups         []updateGroup
}

var updateID = regexp.MustCompile("^plan_[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$")

func (s *Store) saveUpdate(ctx context.Context, j updateJournal) error {
	return s.locked(context.WithoutCancel(ctx), true, func(root *os.Root) error {
		return s.writeUpdate(root, j)
	})
}
func (s *Store) writeUpdate(root *os.Root, j updateJournal) error {
	if err := directory(root, "workspace-updates"); err != nil {
		return err
	}
	// A v1 reader must never interpret a retired approval as executable.
	if j.Retired {
		j.Version = 2
	}
	data, err := domain.Encode(j)
	if err != nil {
		return err
	}
	if err := atomic(root, "workspace-updates/"+j.Report.ID+".json", data); err != nil {
		return err
	}
	// Publish only after the durable checkpoint. Rebuild on the next read.
	s.updates.invalidate()
	return nil
}
func (s *Store) loadUpdate(ctx context.Context, ws, id string) (updateJournal, error) {
	var j updateJournal
	err := s.locked(ctx, false, func(root *os.Root) error {
		var e error
		j, e = readUpdate(root, ws, id, nil)
		return e
	})
	return j, err
}

// The read-only page cache never supplies a journal to apply or retry.
func readUpdate(root *os.Root, ws, id string, memo *updateReadCache) (updateJournal, error) {
	var j updateJournal
	missing := domain.Fail("RESOURCE_NOT_FOUND", "Workspace update not found.")
	if root == nil || !updateID.MatchString(id) {
		return j, missing
	}
	data, e := readMetadata(root, "workspace-updates/"+id+".json", memo != nil)
	if errors.Is(e, os.ErrNotExist) {
		return j, missing
	}
	if e != nil {
		return j, e
	}
	if memo != nil {
		j.sourceDigest = domain.Digest(data)
		if memo.digest == j.sourceDigest && memo.journal.Report.ID == id && memo.journal.Report.Workspace == ws {
			return memo.journal, nil
		}
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if dec.Decode(&j) != nil || len(bytes.Trim(data[dec.InputOffset():], " \t\r\n")) != 0 || (j.Version != 1 && !(j.Version == 2 && j.Retired)) || j.Report.ID != id ||
		(j.Intent != nil && (j.Intent.Version != 1 || j.Intent.Workspace != j.Report.Workspace || !updateID.MatchString(j.Intent.ID))) {
		return j, domain.Fail("SCHEMA_INVALID", "Unreadable workspace update.")
	}
	if j.Report.Workspace != ws {
		return j, missing
	}
	if memo != nil && len(j.Groups) == 0 {
		if j.Report.State == "complete" {
			j.index = indexCompleted(&j)
		}
		memo.digest = j.sourceDigest
		memo.journal = j
	}
	return j, nil
}
func (s *Store) updateCatalog(ctx context.Context, v View) (string, string, error) {
	c := v.Snapshot.Local.Sync
	if c == nil {
		return "disconnected", "", nil
	}
	p, e := s.SyncPrepare(ctx, Change{Command: "sync.download", RequestID: domain.ID("req"), RequestDigest: domain.Hash("sync.download"), Arguments: map[string]any{}}, false)
	if e != nil {
		return "unavailable", "", e
	}
	if p.State == "blocked" || c.RemoteRevision == nil || *c.RemoteRevision != "git:"+p.RemoteHead || v.Snapshot.SyncBase == nil {
		return "review", p.RemoteHead, nil
	}
	return "current", p.RemoteHead, nil
}

func updateStatus(row *UpdateRow, st gitclient.Status, problem *domain.Diagnostic) {
	row.Head, row.Branch, row.Upstream, row.Incoming, row.Outgoing = st.Head, st.Branch, st.Upstream, st.Incoming, st.Outgoing
	if problem == nil {
		problem = st.Error
	}
	switch {
	case problem != nil:
		row.State = "held"
		row.Reason = problem.Code
	case st.Dirty:
		row.State = "dirty"
	case st.Incoming == nil || st.Outgoing == nil:
		row.State = "held"
	case *st.Incoming > 0 && *st.Outgoing > 0:
		row.State = "diverged"
	case *st.Outgoing > 0:
		row.State = "ahead"
	case *st.Incoming > 0:
		row.State = "behind"
	default:
		row.State = "current"
	}
}

func (s *Store) updatePlan(ctx context.Context, ws, verb string, ids []string, planID string, concurrency int) (GitPlan, error) {
	args := map[string]any{"repositoryIds": ids}
	// Existing v1.29 reviews fingerprinted the arguments without a concurrency field.
	if concurrency != 0 {
		args["concurrency"] = concurrency
	}
	p, e := s.GitPrepare(ctx, Change{Command: verb, WorkspaceID: ws, RequestID: domain.StableID("req", planID), RequestDigest: domain.Hash(args), Arguments: args}, false)
	p.Plan.ID = planID
	return p, e
}
func (s *Store) runUpdateGroup(ctx context.Context, p GitPlan, rows map[string]*UpdateRow, r *WorkspaceUpdate, observations map[string]UpdateObservation) error {
	b, e := s.GitApply(ctx, p, domain.StableID("req", []string{"apply", p.Plan.ID}), gitFingerprint(p))
	if e != nil {
		return e
	}
	if observations != nil {
		for _, item := range b.Items {
			a := observations[item.EntityID]
			if item.State == "succeeded" && item.Status != nil {
				a.Remote = "verified"
				if item.Status.FetchedAt != nil {
					a.RemoteAt = *item.Status.FetchedAt
				} else if b.Finished != nil {
					a.RemoteAt = *b.Finished
				}
			} else {
				a.Remote = "failed"
			}
			observations[item.EntityID] = a
		}
	}
	return recordUpdateBatch(b, rows, r)
}

func recordUpdateBatch(b GitBatch, rows map[string]*UpdateRow, r *WorkspaceUpdate) error {
	r.Operations = append(r.Operations, b.ID)
	for _, item := range b.Items {
		row := rows[item.EntityID]
		if row == nil {
			return domain.Fail("SCHEMA_INVALID", "Git result is outside the update selection.")
		}
		if item.Status != nil {
			updateStatus(row, *item.Status, nil)
		}
		if item.State != "succeeded" || item.Status == nil {
			row.State = "failed"
			row.Reason = item.State
			if item.Error != nil {
				row.Reason = item.Error.Code
			}
		} else if b.Plan.Command == "repo.pull" {
			if row.State == "current" && row.Head == row.Target {
				row.State = "updated"
			} else {
				row.State = "failed"
				row.Reason = "VERIFY_REQUIRED"
			}
		}
	}
	return nil
}
func (s *Store) PrepareWorkspaceUpdate(ctx context.Context, ws string, fetch bool) (WorkspaceUpdate, error) {
	return s.PrepareWorkspaceUpdateWithConcurrency(ctx, ws, fetch, 4)
}

func (s *Store) PrepareWorkspaceUpdateWithConcurrency(ctx context.Context, ws string, fetch bool, concurrency int) (WorkspaceUpdate, error) {
	i, proof, err := s.beginUpdate(ctx, ws, fetch, concurrency, "", "", "", nil, nil)
	if err != nil {
		return WorkspaceUpdate{}, err
	}
	return s.prepareIntent(ctx, i, proof)
}

func (s *Store) prepareUpdate(ctx context.Context, ws string, fetch bool, concurrency int, retryOf string, selection map[string]bool, intent *updateIntent, proof string) (WorkspaceUpdate, error) {
	if concurrency < 1 || concurrency > 16 {
		return WorkspaceUpdate{}, domain.Fail("INVALID_ARGUMENT", "Choose 1 to 16 parallel repositories.")
	}
	r := WorkspaceUpdate{RetryOf: retryOf, Concurrency: concurrency, Workspace: ws, State: "checked", Projects: []UpdateRow{}, Operations: []string{}}
	v, e := s.healthView(ctx)
	if e != nil {
		return r, e
	}
	w, local := v.Snapshot.Find(ws)
	if w == nil || local == nil {
		return r, domain.Fail("RESOURCE_NOT_FOUND", "Select a configured workspace.")
	}
	policy, e := s.policy(v)
	if e != nil {
		return r, e
	}
	if proof != domain.Hash([]any{v.Snapshot.CatalogRevision(), v.Snapshot.Local.Revision, policy.Revision}) {
		return r, policyChanged()
	}
	observations := map[string]UpdateObservation{}
	omit := policy.omitted(w, local)
	r.Catalog, r.RemoteHead, e = s.updateCatalog(ctx, v)
	if e != nil {
		return r, e
	}
	if r.Catalog != "disconnected" {
		intent.CatalogCheckedAt = time.Now().UTC().Format(time.RFC3339Nano)
	}
	if r.Catalog == "review" {
		r.State = "blocked"
		observeUpdate(intent, r, observations)
		return r, nil
	}
	ids := []string{}
	for _, repo := range w.Repositories {
		if omit[repo.ID] == "" && (selection == nil || selection[repo.ID]) {
			ids = append(ids, repo.ID)
		}
	}
	if selection != nil && len(ids) != len(selection) {
		return r, domain.Fail("PLAN_STALE", "A failed project is no longer registered. Review the workspace again.")
	}
	r.Projects = make([]UpdateRow, 0, len(ids))
	rows := map[string]*UpdateRow{}
	var groups []updateGroup
	if fetch {
		r.ID = domain.ID("plan")
		r.State = "complete"
	}
	for part := range slices.Chunk(ids, gitPlanTargetLimit) {
		p, e := s.updatePlan(ctx, ws, "repo.fetch", part, domain.ID("plan"), r.Concurrency)
		if e != nil {
			return r, e
		}
		if p.PolicyRevision != policy.Revision {
			return r, policyChanged()
		}
		if p.Plan.CatalogRevision != v.Snapshot.CatalogRevision() || p.Plan.LocalRevision != v.Snapshot.Local.Revision {
			return r, domain.Fail("PLAN_STALE", "Workspace changed during inspection.")
		}
		eligible := []string{}
		for _, t := range p.Targets {
			row := UpdateRow{ID: t.Repository.ID, Path: t.Path}
			updateStatus(&row, t.Status, t.Error)
			observations[row.ID] = UpdateObservation{Before: row.Head, Remote: "unchecked"}
			if row.Reason == "GIT_UPSTREAM_MISSING" && t.Identity != "" {
				remotes, err := s.gitClient().Git(ctx, filepath.Join(p.Root, t.Path), "remote")
				if err == nil && len(remotes) == 0 {
					row.Reason = "LOCAL_ONLY"
				}
			}
			if row.State != "held" {
				eligible = append(eligible, row.ID)
			}
			r.Projects = append(r.Projects, row)
			rows[row.ID] = &r.Projects[len(r.Projects)-1]
		}
		if !fetch || len(eligible) == 0 {
			continue
		}
		if len(eligible) != len(part) {
			// Reuse the inspected targets for this transient fetch plan. GitApply
			// still recomputes the entire selection and verifies its fingerprint.
			p.Targets = slices.DeleteFunc(p.Targets, func(t GitTarget) bool { return rows[t.Repository.ID].State == "held" })
			p.Arguments["repositoryIds"] = eligible
			p.Digest = domain.Hash(p.Arguments)
			p.buildGitActions(nil)
			if e = s.validateGitPlan(p); e != nil {
				return r, e
			}
		}
		if e = s.runUpdateGroup(gitclient.WithReviewedTips(ctx, nil), p, rows, &r, observations); e != nil {
			return r, e
		}
		pulls := []string{}
		for _, id := range eligible {
			if rows[id].State == "behind" {
				pulls = append(pulls, id)
			}
		}
		if len(pulls) == 0 {
			continue
		}
		pull, e := s.updatePlan(ctx, ws, "repo.pull", pulls, domain.ID("plan"), r.Concurrency)
		if e != nil {
			return r, e
		}
		if pull.PolicyRevision != policy.Revision {
			return r, policyChanged()
		}
		if pull.Plan.LocalRevision != v.Snapshot.Local.Revision || pull.Plan.CatalogRevision != v.Snapshot.CatalogRevision() {
			return r, domain.Fail("PLAN_STALE", "Workspace changed during fetch.")
		}
		for _, t := range pull.Targets {
			row := rows[t.Repository.ID]
			if row.Head != t.Status.Head || row.Path != t.Path || domain.Hash(row.Upstream) != domain.Hash(t.Status.Upstream) || domain.Hash(row.Branch) != domain.Hash(t.Status.Branch) {
				return r, domain.Fail("PLAN_STALE", "Checkout changed during fetch.")
			}
			updateStatus(row, t.Status, t.Error)
			if row.State != "behind" {
				return r, domain.Fail("PLAN_STALE", "Review changed branch state.")
			}
			tip, e := s.gitClient().Git(ctx, filepath.Join(pull.Root, t.Path), "rev-parse", "--verify", "@{upstream}^{commit}")
			if e != nil {
				return r, e
			}
			row.Target = string(tip)
			row.State = "ready"
		}
		groups = append(groups, updateGroup{pulls, pull.Plan.ID, gitFingerprint(pull)})
		r.State = "planned"
	}
	observeUpdate(intent, r, observations)
	if fetch {
		e = s.saveUpdate(ctx, updateJournal{Intent: intent, Version: 1, Report: r, Groups: groups, PolicyRevision: policy.Revision})
	}
	return r, e
}

func (s *Store) WorkspaceUpdateResult(ctx context.Context, ws, id string, apply bool) (WorkspaceUpdate, error) {
	j, e := s.loadUpdate(ctx, ws, id)
	if e != nil {
		return WorkspaceUpdate{}, e
	}
	if !apply {
		if e = s.recoverUpdateGroups(ctx, &j); e != nil {
			return WorkspaceUpdate{}, e
		}
		return j.Report, nil
	}
	if j.Report.State == "complete" {
		return j.Report, nil
	}
	lock := s.batchLock(id)
	ok, e := lock.TryLock()
	if e != nil || !ok {
		return WorkspaceUpdate{}, domain.Fail("STATE_LOCKED", "This workspace update is running.")
	}
	defer lock.Close()
	j, e = s.loadUpdate(ctx, ws, id)
	if e != nil {
		return WorkspaceUpdate{}, e
	}
	if j.Retired {
		return j.Report, domain.Fail("PLAN_STALE", "This plan was retired. Review the replacement before applying.")
	}
	r := &j.Report
	before := len(j.Groups)
	if e = s.recoverUpdateGroups(ctx, &j); e != nil {
		return WorkspaceUpdate{}, e
	}
	if len(j.Groups) != before {
		if e = s.saveUpdate(ctx, j); e != nil {
			return *r, e
		}
	}
	if r.State == "complete" {
		return *r, s.finishUpdate(ctx, j)
	}
	v, e := s.healthView(ctx)
	if e != nil {
		return *r, e
	}
	rt := currentRuntime(ctx)
	if (j.Intent == nil || len(j.Intent.Targets) == 0) && rt.Running != rt.Installed {
		return *r, domain.Fail("PLAN_STALE", "Review the update again after restart.")
	}
	if j.Intent != nil {
		if err := s.locked(ctx, false, func(root *os.Root) error {
			current, err := readIntent(root, ws, v.Snapshot.Local.DeviceID)
			if err != nil {
				return err
			}
			if current.ID == j.Intent.ID && current.Nonce != j.Intent.Nonce {
				return domain.Fail("PLAN_STALE", "This update was replanned. Review the new plan.")
			}
			return nil
		}); err != nil {
			return *r, err
		}
	}
	policy, e := s.policy(v)
	if e != nil {
		return *r, e
	}
	if j.Intent != nil {
		i := *j.Intent
		i.State = "planned"
		f, err := flowReview(ctx, i, v, policy, nil, nil)
		if err != nil {
			return *r, err
		}
		if len(f.Details.Reasons) > 0 {
			return *r, staleReview(f.Details.Reasons[0])
		}
	}
	if policy.Revision != j.PolicyRevision {
		return *r, policyChanged()
	}
	catalog, head, e := s.updateCatalog(ctx, v)
	if e != nil {
		return *r, e
	}
	if catalog != r.Catalog || head != r.RemoteHead || catalog == "review" {
		return *r, domain.Fail("PLAN_STALE", "Review the changed catalog first.")
	}
	rows := r.indexRows()
	for len(j.Groups) > 0 {
		g := j.Groups[0]
		p, reasons, e := s.reviewGroup(ctx, *r, rows, g)
		if e != nil {
			return *r, e
		}
		if len(reasons) > 0 {
			return *r, staleReview(reasons[0])
		}
		tips := map[string]string{}
		for _, key := range g.IDs {
			tips[key] = rows[key].Target
		}
		if e = s.runUpdateGroup(gitclient.WithReviewedTips(ctx, tips), p, rows, r, nil); e != nil {
			return *r, e
		}
		j.finishGroup()
		if e = s.saveUpdate(ctx, j); e != nil {
			return *r, e
		}
	}
	return *r, s.finishUpdate(ctx, j)
}
