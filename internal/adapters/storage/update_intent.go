package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"time"

	"warigari/internal/domain"
)

// Process is an opaque UI instance ID. CLI invocations are independent.
type UpdateRuntime struct {
	Running, Installed, Process string
}
type updateRuntimeKey struct{}

func WithUpdateRuntime(ctx context.Context, r UpdateRuntime) context.Context {
	return context.WithValue(ctx, updateRuntimeKey{}, r)
}
func currentRuntime(ctx context.Context) UpdateRuntime {
	r, _ := ctx.Value(updateRuntimeKey{}).(UpdateRuntime)
	return r
}

type updateIntent struct {
	Version                                    int
	ID, Workspace, Device, Nonce               string
	StartedVersion, Process, Running           string
	Connection, Policy, State, PlanID, RetryOf string
	CatalogRevision                            string
	Concurrency                                int
	Fetch                                      bool
	Targets                                    map[string]string
	Names                                      map[string]string
	CheckedSHA, AcceptedSHA, CatalogCheckedAt  string
	Observations                               []UpdateObservation
}

func (i updateIntent) restarted(rt UpdateRuntime) bool {
	return rt.Running != rt.Installed || (i.Running != "" && i.Running != rt.Running) || (i.Process != "" && rt.Process != "" && i.Process != rt.Process)
}

type UpdateObservation struct {
	ID       string `json:"repositoryId"`
	State    string `json:"state"`
	Reason   string `json:"reason,omitempty"`
	Before   string `json:"beforeHead,omitempty"`
	After    string `json:"afterHead,omitempty"`
	RemoteAt string `json:"remoteCheckedAt,omitempty"`
	Remote   string `json:"remote"`
}

type UpdateFlow struct {
	Details           *UpdateReview       `json:"reviewDetails,omitempty"`
	Coverage          *UpdateCoverage     `json:"coverage,omitempty"`
	Names             map[string]string   `json:"names,omitempty"`
	RequiresReview    bool                `json:"requiresReview"`
	Workspace         string              `json:"workspaceId"`
	ID                string              `json:"intentId,omitempty"`
	PlanID            string              `json:"planId,omitempty"`
	RetryOf           string              `json:"retryOf,omitempty"`
	State             string              `json:"state"`
	Review            string              `json:"review,omitempty"`
	StartedVersion    string              `json:"startedVersion,omitempty"`
	Running           string              `json:"runningVersion"`
	Installed         string              `json:"installedVersion"`
	Restart           bool                `json:"restartRequired"`
	Concurrency       int                 `json:"concurrency,omitempty"`
	Fetch             bool                `json:"fetch"`
	PolicyChanged     bool                `json:"policyChanged"`
	ConnectionChanged bool                `json:"connectionChanged"`
	Checked           string              `json:"checkedSHA,omitempty"`
	Accepted          string              `json:"acceptedSHA,omitempty"`
	CatalogAt         string              `json:"catalogCheckedAt,omitempty"`
	Selected          []string            `json:"selected"`
	Added             []string            `json:"added"`
	Removed           []string            `json:"removed"`
	Changed           []string            `json:"changed"`
	Excluded          []string            `json:"excluded"`
	Projects          []UpdateObservation `json:"projects"`
	Counts            map[string]int      `json:"counts"`
}

func updateConnection(s domain.Snapshot) string {
	if s.Local.Sync == nil {
		return ""
	}
	c := *s.Local.Sync
	c.AcceptedRevision = nil
	c.RemoteRevision = nil
	return domain.Hash(c)
}
func acceptedSHA(s domain.Snapshot) string {
	if c := s.Local.Sync; c != nil && c.RemoteRevision != nil {
		return strings.TrimPrefix(*c.RemoteRevision, "git:")
	}
	return ""
}
func updateTargets(w *domain.Workspace, l *domain.LocalWorkspace, p placementPolicy) (map[string]string, map[string]string) {
	omitted := p.omitted(w, l)
	targets := map[string]string{}
	paths, bindings := domain.WorkspacePaths(*w), bindingsByID(l)
	for _, r := range w.Repositories {
		if omitted[r.ID] == "" {
			// The applied catalog revision can advance without moving the checkout.
			var placement any
			if b := bindings[r.ID]; b != nil {
				placement = []any{b.ActualPath, b.Orphaned, b.DirectoryIdentity}
			}
			targets[r.ID] = domain.Hash([]any{l.Root, paths[r.ID], r.GitHub, r.Source, placement})
		}
	}
	return targets, omitted
}
func intentPath(ws string) string { return "workspace-intents/" + ws + ".json" }
func readIntent(root *os.Root, ws, device string) (updateIntent, error) {
	var i updateIntent
	if root == nil {
		return i, nil
	}
	raw, err := read(root, intentPath(ws))
	if errors.Is(err, os.ErrNotExist) {
		return i, nil
	}
	if err != nil {
		return i, err
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	if _, err = domain.Parse(raw); err != nil || d.Decode(&i) != nil || i.Version != 1 || i.Workspace != ws || i.Device != device || !updateID.MatchString(i.ID) || i.Targets == nil || i.Concurrency < 1 || i.Concurrency > 16 {
		return updateIntent{}, domain.Fail("SCHEMA_INVALID", "Unrecognized local update intent. The document was preserved.")
	}
	for id, digest := range i.Targets {
		if !restoreRepositoryID.MatchString(id) || !policyRevision.MatchString(digest) {
			return updateIntent{}, domain.Fail("SCHEMA_INVALID", "Invalid update target.")
		}
	}
	if !slices.Contains([]string{"pending", "blocked", "checked", "planned", "complete"}, i.State) {
		return updateIntent{}, domain.Fail("SCHEMA_INVALID", "Invalid update intent state.")
	}
	return i, nil
}
func writeIntent(root *os.Root, i updateIntent) error {
	if err := directory(root, "workspace-intents"); err != nil {
		return err
	}
	data, err := domain.Encode(i)
	if err != nil {
		return err
	}
	if _, err = domain.Parse(data); err != nil {
		return err
	}
	return atomic(root, intentPath(i.Workspace), data)
}

func flowReview(ctx context.Context, i updateIntent, v View, p placementPolicy, index *updatePageIndex, page *UpdatePage) (UpdateFlow, error) {
	rt := currentRuntime(ctx)
	f := UpdateFlow{
		ID: i.ID, Workspace: i.Workspace, PlanID: i.PlanID, RetryOf: i.RetryOf, State: i.State,
		StartedVersion: i.StartedVersion, Running: rt.Running, Installed: rt.Installed, Restart: rt.Installed != rt.Running,
		Concurrency: i.Concurrency, Fetch: i.Fetch, Checked: i.CheckedSHA, Accepted: i.AcceptedSHA, CatalogAt: i.CatalogCheckedAt,
		Selected: []string{}, Added: []string{}, Removed: []string{}, Changed: []string{}, Excluded: []string{},
		Projects: []UpdateObservation{}, Counts: map[string]int{},
	}
	if i.ID == "" {
		f.State = "none"
		return f, nil
	}
	w, local := v.Snapshot.Find(i.Workspace)
	if w == nil || local == nil {
		return f, domain.Fail("RESOURCE_NOT_FOUND", "Reconnect the original workspace before continuing.")
	}

	f.PolicyChanged = i.Policy != p.Revision
	f.ConnectionChanged = i.Connection != updateConnection(v.Snapshot)
	if index != nil && page != nil {
		index.projectFlow(&f, i, page.Projects)
		return f, nil
	}
	targets, omitted := updateTargets(w, local, p)
	for id, was := range i.Targets {
		switch {
		case omitted[id] != "":
			f.Excluded = append(f.Excluded, id)
		case targets[id] == "":
			f.Removed = append(f.Removed, id)
		default:
			f.Selected = append(f.Selected, id)
			if targets[id] != was {
				f.Changed = append(f.Changed, id)
			}
		}
	}
	for id := range targets {
		if i.Targets[id] == "" && i.RetryOf == "" {
			f.Added = append(f.Added, id)
		}
	}
	for _, ids := range [][]string{f.Selected, f.Removed, f.Added, f.Changed, f.Excluded} {
		slices.Sort(ids)
	}
	if i.State == "pending" || i.State == "blocked" || i.State == "planned" {
		reasons := selectionReasons(i, f, rt, v.Snapshot.CatalogRevision(), acceptedSHA(v.Snapshot))
		f.Details = &UpdateReview{CheckedAt: time.Now().UTC().Format(time.RFC3339Nano), Reasons: append([]ReviewReason{}, reasons...), Remaining: []string{}}
		f.RequiresReview = i.State != "planned" || len(reasons) > 0
	}
	if f.RequiresReview {
		f.Names = map[string]string{}
		for _, r := range w.Repositories {
			f.Names[r.ID] = r.DirectoryName
		}
		for _, id := range f.Removed {
			if name := i.Names[id]; name != "" {
				f.Names[id] = name
			}
		}
	}
	if i.State == "pending" || i.State == "blocked" || i.State == "planned" {
		f.Accepted = acceptedSHA(v.Snapshot)
		f.Review = domain.Hash([]any{i.ID, i.Nonce, i.State, i.Fetch, i.Concurrency, i.RetryOf, v.Snapshot.CatalogRevision(), v.Snapshot.Local.Revision, p.Revision, rt, f.Selected})
	}
	for _, row := range i.Observations {
		f.Counts[row.State]++
		f.Projects = append(f.Projects, row)
	}
	return f, nil
}

func (s *Store) UpdateFlow(ctx context.Context, ws, plan string) (UpdateFlow, error) {
	var f UpdateFlow
	var saved updateJournal
	if plan != "" {
		var err error
		saved, err = s.savedUpdate(ctx, ws, plan, true)
		if err != nil {
			return f, err
		}
		if err = s.recoverUpdateGroups(ctx, &saved); err != nil {
			return f, err
		}
	}
	return s.describeUpdate(ctx, ws, plan, saved, nil)
}

func (s *Store) describeUpdate(ctx context.Context, ws, plan string, saved updateJournal, page *UpdatePage) (UpdateFlow, error) {
	var f UpdateFlow
	err := s.locked(ctx, false, func(root *os.Root) error {
		v, err := s.loadBase(root, false)
		if err != nil {
			return err
		}
		p, err := readPolicy(root, v.Snapshot.Local.DeviceID)
		if err != nil {
			return err
		}
		var i updateIntent
		if plan == "" {
			i, err = readIntent(root, ws, v.Snapshot.Local.DeviceID)
			if err != nil {
				return err
			}
		} else if saved.Intent != nil {
			i = *saved.Intent
			i.State = saved.Report.State
			i.PlanID = plan
			if saved.index == nil {
				i.Observations = slices.Clone(i.Observations)
				mergeObservations(&i, saved.Report)
			}
		}
		i.Workspace = ws
		f, err = flowReview(ctx, i, v, p, saved.index, page)
		if page == nil && (plan != "" || i.ID != "") {
			var c UpdateCoverage
			if saved.index != nil {
				c = saved.index.coverage
			} else {
				c = updateCoverage(&i, saved.Report)
			}
			f.Coverage = &c
		}
		if plan != "" {
			f.Review = ""
			f.Accepted = i.AcceptedSHA
		}
		return err
	})
	return f, err
}

func mergeObservations(i *updateIntent, r WorkspaceUpdate) {
	rows := r.indexRows()
	for n := range i.Observations {
		a := &i.Observations[n]
		if row := rows[a.ID]; row != nil {
			a.State, a.Reason = row.State, row.Reason
			if row.State == "updated" {
				a.After = row.Head
			}
		}
	}
}

// Start or consume a review while holding the same lock as policy and catalog
// changes. Only the intersection can survive a resume, even on a second pause.
func (s *Store) beginUpdate(ctx context.Context, ws string, fetch bool, limit int, id, review, retry string, selection map[string]bool, prior *updateJournal) (updateIntent, string, error) {
	var i updateIntent
	var evidence string
	err := s.locked(ctx, true, func(root *os.Root) error {
		v, err := s.loadBase(root, false)
		if err != nil {
			return err
		}
		w, local := v.Snapshot.Find(ws)
		if w == nil || local == nil {
			return domain.Fail("RESOURCE_NOT_FOUND", "Select a configured workspace.")
		}
		p, err := readPolicy(root, v.Snapshot.Local.DeviceID)
		if err != nil {
			return err
		}
		old, err := readIntent(root, ws, v.Snapshot.Local.DeviceID)
		if err != nil {
			return err
		}
		rt := currentRuntime(ctx)
		targets, _ := updateTargets(w, local, p)
		if id != "" {
			f, err := flowReview(ctx, old, v, p, nil, nil)
			if err != nil {
				return err
			}
			if (old.State == "planned" && (prior == nil || old.PlanID != prior.Report.ID)) || old.ID != id || review == "" || review != f.Review || f.Restart {
				return domain.Fail("PLAN_STALE", "Review the updated selection before continuing.")
			}
			if len(f.Selected) == 0 {
				return domain.Fail("PLAN_BLOCKED", "No original targets remain. Start a separate update.")
			}
			for key := range targets {
				if old.Targets[key] == "" {
					delete(targets, key)
				}
			}
			i = old
		} else {
			if limit < 1 || limit > 16 {
				return domain.Fail("INVALID_ARGUMENT", "Choose 1 to 16 parallel repositories.")
			}
			i = updateIntent{Version: 1, ID: domain.ID("plan"), Device: v.Snapshot.Local.DeviceID, Workspace: ws, StartedVersion: rt.Running, Concurrency: limit, Fetch: fetch, RetryOf: retry}
			if selection != nil && prior == nil {
				for key := range targets {
					if !selection[key] {
						delete(targets, key)
					}
				}
				if len(targets) != len(selection) {
					return policyChanged()
				}
			}
		}
		if prior != nil {
			if prior.Intent.Device != v.Snapshot.Local.DeviceID {
				return domain.Fail("PLAN_DEVICE_MISMATCH", "Review the update on its original device.")
			}
			if rt.Running != rt.Installed {
				return domain.Fail("PLAN_BLOCKED", "Restart before replanning this update.")
			}
			if old.ID == prior.Intent.ID && old.Nonce != prior.Intent.Nonce {
				return domain.Fail("PLAN_STALE", "A newer selection replaced this plan.")
			}
			for key := range targets {
				if !selection[key] {
					delete(targets, key)
				}
			}
			if len(targets) == 0 {
				return domain.Fail("PLAN_BLOCKED", "No remaining projects are eligible on this device.")
			}
			// No later group may have a journal after an unstarted group.
			for _, g := range prior.Groups {
				if _, err := s.readGitBatchFile(root, gitOperationID(g.PlanID)); !errors.Is(err, os.ErrNotExist) {
					if err != nil {
						return err
					}
					return domain.Fail("STATE_LOCKED", "Inspect the recorded Git operation in History before continuing.")
				}
			}
			i.RetryOf = prior.Report.ID
			prior.Retired = true
			if err := s.writeUpdate(root, *prior); err != nil {
				return err
			}
		}
		i.Process = rt.Process
		i.Running = rt.Running
		i.Policy = p.Revision
		i.Connection = updateConnection(v.Snapshot)
		i.CatalogRevision = v.Snapshot.CatalogRevision()
		i.Targets = targets
		i.Names = map[string]string{}
		for _, r := range w.Repositories {
			if targets[r.ID] != "" {
				i.Names[r.ID] = r.DirectoryName
			}
		}
		i.Nonce = domain.ID("req")
		i.State = "pending"
		i.CheckedSHA = ""
		i.CatalogCheckedAt = ""
		i.PlanID = ""
		i.Observations = nil
		i.AcceptedSHA = acceptedSHA(v.Snapshot)
		evidence = domain.Hash([]any{v.Snapshot.CatalogRevision(), v.Snapshot.Local.Revision, p.Revision})
		return writeIntent(root, i)
	})
	return i, evidence, err
}

func (s *Store) finishUpdate(ctx context.Context, j updateJournal) error {
	if j.Intent == nil {
		return nil
	}
	completed := *j.Intent
	completed.PlanID = j.Report.ID
	completed.State = j.Report.State
	mergeObservations(&completed, j.Report)
	err := s.finishIntent(ctx, completed)
	if err != nil && gitProblemCode(err) == "PLAN_STALE" {
		return nil
	}
	return err
}

func (s *Store) finishIntent(ctx context.Context, i updateIntent) error {
	return s.locked(context.WithoutCancel(ctx), true, func(root *os.Root) error {
		old, err := readIntent(root, i.Workspace, i.Device)
		if err != nil {
			return err
		}
		if old.Nonce != i.Nonce {
			return domain.Fail("PLAN_STALE", "A newer update replaced this selection.")
		}
		return writeIntent(root, i)
	})
}

func (s *Store) StartUpdate(ctx context.Context, ws string, fetch bool, limit int) (UpdateFlow, error) {
	_, _, err := s.beginUpdate(ctx, ws, fetch, limit, "", "", "", nil, nil)
	if err != nil {
		return UpdateFlow{}, err
	}
	return s.UpdateFlow(ctx, ws, "")
}
func (s *Store) ResumeUpdate(ctx context.Context, ws, id, review string) (UpdateFlow, error) {
	current, err := s.UpdateFlow(ctx, ws, "")
	if err != nil {
		return UpdateFlow{}, err
	}
	if current.State == "planned" {
		if _, err = s.replanRemaining(ctx, ws, current.PlanID, id, review); err != nil {
			return UpdateFlow{}, err
		}
		return s.UpdateFlow(ctx, ws, "")
	}
	i, proof, err := s.beginUpdate(ctx, ws, false, 0, id, review, "", nil, nil)
	if err != nil {
		return UpdateFlow{}, err
	}
	_, err = s.prepareIntent(ctx, i, proof)
	if err != nil {
		return UpdateFlow{}, err
	}
	return s.UpdateFlow(ctx, ws, "")
}
func (s *Store) prepareIntent(ctx context.Context, i updateIntent, proof string) (WorkspaceUpdate, error) {
	if rt := currentRuntime(ctx); rt.Running != rt.Installed {
		return WorkspaceUpdate{}, domain.Fail("PLAN_BLOCKED", "Restart before planning this update.")
	}
	selection := map[string]bool{}
	for id := range i.Targets {
		selection[id] = true
	}
	r, err := s.prepareUpdate(ctx, i.Workspace, i.Fetch, i.Concurrency, i.RetryOf, selection, &i, proof)
	if err != nil {
		return r, err
	}
	i.State, i.PlanID = r.State, r.ID
	return r, s.finishIntent(ctx, i)
}

func observeUpdate(i *updateIntent, r WorkspaceUpdate, observations map[string]UpdateObservation) {
	i.CheckedSHA = r.RemoteHead

	for _, row := range r.Projects {
		a := observations[row.ID]
		a.ID = row.ID
		a.State = row.State
		a.Reason = row.Reason
		i.Observations = append(i.Observations, a)
	}
}

func (flow *UpdateFlow) Compact(ids []string) {
	flow.Projects = slices.DeleteFunc(flow.Projects, func(row UpdateObservation) bool { return !slices.Contains(ids, row.ID) })
	if !flow.RequiresReview {
		flow.Selected = []string{}
		flow.Removed = []string{}
		flow.Changed = []string{}
		flow.Added = []string{}
		flow.Excluded = []string{}
	}
}
