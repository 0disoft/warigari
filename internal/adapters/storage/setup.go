package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"slices"
	"strings"

	"warigari/internal/domain"
)

type SetupInput struct {
	ContinueIndependent bool     `json:"continueIndependent,omitempty"`
	NetworkLimit        int      `json:"networkLimit,omitempty"`
	Profiles            []string `json:"profileIds,omitempty"`
	Workspace           string   `json:"workspaceId"`
	Mode                string   `json:"mode"`
	IDs                 []string `json:"repositoryIds,omitempty"`
	Profile             string   `json:"profileId,omitempty"`
	Names               []string `json:"credentialNames,omitempty"`
}
type SetupRecord struct {
	PackBytes int64        `json:"packBytes,omitempty"`
	Batches   []SetupBatch `json:"batches,omitempty"`
	SetupInput
	ID        string   `json:"setupId"`
	Version   int      `json:"schemaVersion"`
	Stage     string   `json:"stage"`
	Jobs      []string `json:"jobIds,omitempty"`
	Plans     []string `json:"planIds,omitempty"`
	Cancelled bool     `json:"cancelled,omitempty"`
}
type SetupItem struct {
	ID     string `json:"repositoryId"`
	Path   string `json:"path"`
	Action string `json:"action"`
	Remote string `json:"remote,omitempty"`
	Commit string `json:"commit,omitempty"`
}

// WithSetupPlacements adds presentation evidence without changing SetupRecord or the approval digest.
func WithSetupPlacements(ctx context.Context) context.Context {
	return context.WithValue(ctx, placementEvidenceKey{}, true)
}

type SetupReport struct {
	Placements      []RestorePlacement `json:"placements,omitempty"`
	clones          []setupClone
	selectedProfile string
	SetupRecord
	Completed   []string              `json:"completed"`
	Pending     []string              `json:"pending"`
	Manual      []string              `json:"manual"`
	Retryable   bool                  `json:"retryable"`
	Ready       bool                  `json:"ready"`
	Review      string                `json:"review,omitempty"`
	Approval    string                `json:"approval,omitempty"`
	Items       []SetupItem           `json:"items,omitempty"`
	Tools       []EnvironmentAction   `json:"tools,omitempty"`
	Checks      []EnvironmentCheck    `json:"checks,omitempty"`
	Credentials []CredentialReadiness `json:"credentials,omitempty"`
	change      Change
	evidence    string
}

var setupID = regexp.MustCompile(`^setup_[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$`)

func setupPath(id string) string { return "setups/" + id + ".json" }

func readSetup(root *os.Root, id string) (SetupRecord, error) {
	var r SetupRecord
	if !setupID.MatchString(id) {
		return r, domain.Fail("INVALID_ARGUMENT", "Invalid setup ID.")
	}
	if root == nil {
		return r, domain.Fail("RESOURCE_NOT_FOUND", "No setup is recorded.")
	}
	data, err := read(root, setupPath(id))
	if errors.Is(err, os.ErrNotExist) {
		return r, domain.Fail("RESOURCE_NOT_FOUND", "Setup not found.")
	}
	if err != nil {
		return r, err
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if !json.Valid(data) || decoder.Decode(&r) != nil || r.Version != 1 || r.ID != id || r.Workspace == "" {
		return r, domain.Fail("SCHEMA_INVALID", "The local setup record is unsupported or unreadable.")
	}
	return r, nil
}
func (s *Store) SetupHistory(ctx context.Context) ([]SetupRecord, error) {
	out := []SetupRecord{}
	err := s.locked(ctx, false, func(root *os.Root) error {
		if root == nil {
			return nil
		}
		dir, err := root.Open("setups")
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		defer dir.Close()
		entries, err := dir.ReadDir(-1)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			id, ok := strings.CutSuffix(entry.Name(), ".json")
			if !ok || !setupID.MatchString(id) {
				continue
			}
			r, err := readSetup(root, id)
			if err != nil {
				return err
			}
			out = append(out, r)
		}
		return nil
	})
	return out, err
}

// Setup v1 records also serve older readers. Keep comparison-only evidence
// separate and bind it to the exact setup record it describes.
type setupRevisions struct {
	Digest   string            `json:"digest"`
	Profiles map[string]string `json:"profiles"`
}

func (r SetupRecord) withoutRevisions() SetupRecord {
	r.Batches = slices.Clone(r.Batches)
	for i := range r.Batches {
		r.Batches[i].Revision = ""
	}
	return r
}

func (s *Store) comparedSetup(ctx context.Context, id, profile, revision string) (SetupRecord, error) {
	var r SetupRecord
	err := s.locked(ctx, false, func(root *os.Root) error {
		var err error
		r, err = readSetup(root, id)
		if err != nil {
			return err
		}
		raw, err := read(root, setupPath(id)+".revisions")
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		var proof setupRevisions
		if _, err = domain.Parse(raw); err != nil || json.Unmarshal(raw, &proof) != nil {
			return domain.Fail("SCHEMA_INVALID", "The setup revision evidence is unreadable. Review setup again.")
		}
		if proof.Digest == domain.Hash(r.withoutRevisions()) && proof.Profiles[profile] == revision {
			for i, b := range r.Batches {
				if b.Profile == profile {
					r.Batches[i].Revision = revision
				}
			}
		}
		return nil
	})
	return r, err
}

func (s *Store) saveSetup(ctx context.Context, r SetupRecord) error {
	return s.locked(context.WithoutCancel(ctx), true, func(root *os.Root) error {
		if err := directory(root, "setups"); err != nil {
			return err
		}
		pins := map[string]string{}
		for _, b := range r.Batches {
			if b.Profile != "" && b.Revision != "" {
				pins[b.Profile] = b.Revision
			}
		}
		if len(pins) > 0 {
			r = r.withoutRevisions()
			proof, err := domain.Encode(setupRevisions{Digest: domain.Hash(r), Profiles: pins})
			if err != nil {
				return err
			}
			if err = atomic(root, setupPath(r.ID)+".revisions", proof); err != nil {
				return err
			}
		}
		data, err := domain.Encode(r)
		if err != nil {
			return err
		}
		return atomic(root, setupPath(r.ID), data)
	})
}
func (s *Store) PlanSetup(ctx context.Context, in SetupInput, tools EnvironmentTools) (SetupReport, error) {
	if in.ContinueIndependent && in.Mode != "all" && in.Mode != "selected" {
		return SetupReport{}, domain.Fail("INVALID_ARGUMENT", "Choose all or selected projects to continue independent clone groups.")
	}
	if _, err := networkLimit(in.NetworkLimit); err != nil {
		return SetupReport{}, err
	}
	r := SetupRecord{SetupInput: in, ID: domain.ID("setup"), Version: 1}
	report, err := s.assessSetup(ctx, r, tools)
	if err != nil {
		return report, err
	}
	return report, s.saveSetup(ctx, report.SetupRecord)
}

func (s *Store) assessSetup(ctx context.Context, r SetupRecord, tools EnvironmentTools) (SetupReport, error) {
	includePlacements, _ := ctx.Value(placementEvidenceKey{}).(bool)
	out := SetupReport{SetupRecord: r, Completed: []string{}, Pending: []string{}, Manual: []string{}}
	if r.Cancelled {
		out.Stage = "cancelled"
		return out, nil
	}
	if (r.Mode == "session") != (r.Profile != "" || len(r.Profiles) > 0) || (r.Profile != "" && len(r.Profiles) > 0) || (r.Mode == "selected") != (len(r.IDs) > 0) ||
		!slices.Contains([]string{"all", "selected", "session", "reconnect", "catalog"}, r.Mode) {
		return out, domain.Fail("INVALID_ARGUMENT", "Choose a setup mode with its matching project or session selection.")
	}
	v, err := s.healthView(ctx)
	if err != nil {
		return out, err
	}
	w, local := v.Snapshot.Find(r.Workspace)
	if w == nil {
		return out, domain.Fail("RESOURCE_NOT_FOUND", "Select an existing workspace.")
	}
	out.Completed = append(out.Completed, "workspace")
	if cfg := v.Snapshot.Local.Sync; cfg != nil && cfg.AcceptedRevision != nil {
		out.Completed = append(out.Completed, "catalog")
	} else if r.Mode == "catalog" {
		out.Stage = "catalog"
		out.Manual = []string{"catalog"}
		out.Pending = []string{"catalog"}
		return out, nil
	}
	if r.Mode == "catalog" {
		out.Stage = "complete"
		return out, nil
	}
	out.Pending = []string{"root", "discovery", "checkout", "runtime", "credentials", "verification"}
	advance := func() { out.Completed = append(out.Completed, out.Pending[0]); out.Pending = out.Pending[1:] }
	block := func(stage string) (SetupReport, error) {
		out.Stage = stage
		out.Manual = []string{stage}
		out.Retryable = true
		return out, nil
	}
	if local == nil || local.Root == "" {
		return block("root")
	}
	_, rootID, err := VerifyRoot(local.Root, s.Directory, nil)
	if err != nil {
		return block("root")
	}
	advance()
	if tools.Available["git"] != "available" {
		return block("git")
	}
	policy, err := s.policy(v)
	if err != nil {
		return out, err
	}
	omit := policy.omitted(w, local)
	ids := slices.Clone(r.IDs)
	if r.Mode == "all" || r.Mode == "reconnect" {
		for _, repo := range w.Repositories {
			if omit[repo.ID] == "" {
				ids = append(ids, repo.ID)
			}
		}
	}
	approve := func(action, evidence string) (SetupReport, error) {
		out.Stage = out.Pending[0]
		out.Approval = action
		out.evidence = evidence
		out.Review = r.ID + ":" + domain.Hash([]any{r.SetupInput, rootID, v.Digest, policy.Revision, action, evidence, out.Items})
		return out, nil
	}
	if r.Mode == "session" {
		profiles := r.Profiles
		if r.Profile != "" {
			profiles = []string{r.Profile}
		}
		seen := map[string]bool{}
		var active string
		conflict := false
		out.Batches = nil
		for _, profile := range profiles {
			review, err := s.reviewRestoreProfile(ctx, profile, includePlacements)
			if err != nil {
				return out, err
			}
			if includePlacements {
				attempts, e := s.profileRestoreAttempts(ctx, profile)
				if e != nil {
					return out, e
				}
				out.Placements = append(out.Placements, profileOverview(profile, review, attempts).Rows...)
			}
			b := SetupBatch{State: "complete", Profile: profile, Revision: review.Revision}
			for _, row := range review.Rows {
				if row.WorkspaceID != r.Workspace || seen[row.PlacementID] {
					return out, domain.Fail("INVALID_ARGUMENT", "Choose profiles with distinct placements within one workspace.")
				}
				seen[row.PlacementID] = true
				b.IDs = append(b.IDs, row.PlacementID)
				out.Items = append(out.Items, SetupItem{row.PlacementID, row.Path, row.Action, row.Origin, row.Commit})
				switch row.Action {
				case "reuse":
					b.Done++
				case "conflict":
					conflict = true
					b.Failed++
				default:
					b.Waiting++
				}
			}
			if b.Failed > 0 {
				b.State = "failed"
			} else if b.Waiting > 0 {
				b.State = "waiting"
				if active == "" {
					active = review.Review
					out.selectedProfile = profile
					b.State = "review"
				}
			}
			out.Batches = append(out.Batches, b)
		}
		advance()
		if conflict {
			return block("checkout")
		}
		if active != "" {
			return approve("profile", active)
		}
	} else {
		if len(ids) == 0 && len(omit) > 0 {
			out.Stage = "complete"
			out.Pending = []string{}
			return out, nil
		}
		if len(ids) == 0 || len(ids) > setupProjectLimit {
			return out, domain.Fail("INVALID_ARGUMENT", "Choose 1 to 2048 projects for setup.")
		}
		next, err := s.setupNext(ctx, r.Workspace, ids)
		if err != nil {
			return out, err
		}
		if next.Review.CatalogRevision != v.Snapshot.CatalogRevision() || next.Review.LocalRevision != v.Snapshot.Local.Revision {
			return out, domain.Fail("PLAN_STALE", "Workspace changed during setup.")
		}
		advance()
		if includePlacements {
			out.Placements = selectionOverview(r.Workspace, "", next).Rows
		}
		pending := false
		var bind map[string]any
		for i, a := range next.Actions {
			row := next.Review.Projects[i]
			item := SetupItem{ID: row.ID, Path: row.DesiredPath, Action: a.Kind, Remote: row.remote}
			if a.Kind != "connected" {
				pending = true
			}
			candidates := next.Review.Checkouts[row.CheckoutGroup]
			if a.Kind == "choose-checkout" && len(candidates) == 1 && next.Review.ScanComplete != nil && *next.Review.ScanComplete {
				c := candidates[0]
				item.Path = c.Path
				if bind == nil && c.DirectoryIdentity != "" {
					item.Action = "bind"
					bind = map[string]any{"repositoryId": row.ID, "relativePath": c.Path, "expectedDirectoryIdentity": c.DirectoryIdentity}
				}
			}
			if r.Mode == "reconnect" && item.Action == "preview-clone" {
				item.Action = "missing"
			}
			out.Items = append(out.Items, item)
		}
		out.Batches = setupBatches(out.Items, r.Batches)
		if pending {
			out.change = Change{WorkspaceID: r.Workspace, RequestID: domain.ID("req")}
			switch {
			case bind != nil:
				out.change.Command = "repo.bind"
				out.change.Arguments = bind
			case r.Mode != "reconnect":
				evidence, err := s.reviewSetupClones(ctx, &out)
				if err != nil {
					return out, err
				}
				if evidence == "" {
					return block("checkout")
				}
				return approve("clone", evidence)
			default:
				return block("checkout")
			}
			out.change.RequestDigest = domain.Hash(out.change.Arguments)
			if bind != nil {
				plan, err := s.Prepare(ctx, out.change, false)
				if err != nil {
					return out, err
				}
				if plan.File == nil || plan.Plan.State != "ready" {
					return block("checkout")
				}
				return approve("bind", domain.Hash([]any{bind, plan.File.RootIdentity, plan.Plan.CatalogRevision, plan.Plan.LocalRevision}))
			}
			return block("checkout")
		}
	}
	advance()
	opts := EnvironmentOptions{IDs: ids, Names: r.Names, Profiles: r.Profiles, Profile: r.Profile}
	env, err := s.Environment(ctx, r.Workspace, opts, tools)
	if err != nil {
		return out, err
	}
	out.Tools, out.Checks, out.Credentials = env.Actions, env.Checks, env.Readiness.Credentials
	for _, a := range env.Actions {
		if a.State == "install" {
			return approve("runtime", env.Review)
		}
	}
	for _, c := range env.Checks {
		if slices.Contains(c.Issues, "runtime") {
			return block("runtime")
		}
	}
	advance()
	for _, c := range env.Readiness.Credentials {
		if c.State != "available" {
			return block("credentials")
		}
	}
	advance()
	if env.Ready != len(env.Checks) || len(env.Checks) == 0 {
		return block("verification")
	}
	advance()
	out.Ready = true
	out.Stage = "complete"
	return out, nil
}
func setupTargets(plan GitPlan) string {
	// A fresh observation timestamp does not change the reviewed destination.
	plan.Targets = slices.Clone(plan.Targets)
	for i := range plan.Targets {
		plan.Targets[i].Status.ObservedAt = ""
	}
	return domain.Hash([]any{plan.RootIdentity, plan.Plan.CatalogRevision, plan.Plan.LocalRevision, plan.Targets})
}

func (s *Store) ContinueSetup(ctx context.Context, id, action, review string, tools EnvironmentTools) (SetupReport, error) {
	var out SetupReport
	err := s.withStoreLock(ctx, false, ".setup-lock", func(root *os.Root) error {
		r, err := readSetup(root, id)
		if err != nil {
			return err
		}
		if action == "cancel" {
			r.Cancelled = true
			r.Stage = "cancelled"
			out = SetupReport{SetupRecord: r, Completed: []string{}, Pending: []string{}, Manual: []string{}}
			return s.saveSetup(ctx, r)
		}
		out, err = s.assessSetup(ctx, r, tools)
		if err != nil {
			return err
		}
		if action == "verify" {
			return nil
		}
		if action == "resume" {
			return s.saveSetup(ctx, out.SetupRecord)
		}
		if action != "apply" || review == "" || review != out.Review {
			return domain.Fail("PLAN_STALE", "Review the remaining setup work before applying it.")
		}
		if err := requireApprovedJob(ctx, true); err != nil {
			return err
		}
		job := ctx.Value(approvedJobContextKey{}).(string)
		out.Jobs = append(out.Jobs, job)
		if err := s.saveSetup(ctx, out.SetupRecord); err != nil {
			return err
		}
		if err := s.applySetupStep(ctx, &out, tools); err != nil {
			return err
		}
		updated, err := s.assessSetup(ctx, out.SetupRecord, tools)
		if err != nil {
			return err
		}
		out = updated
		return s.saveSetup(ctx, out.SetupRecord)
	})
	return out, err
}
func (s *Store) applySetupStep(ctx context.Context, r *SetupReport, tools EnvironmentTools) error {
	record := func(id string) error {
		r.Plans = append(r.Plans, id)
		return s.saveSetup(ctx, r.SetupRecord)
	}
	c := r.change
	switch r.Approval {
	case "bind":
		p, err := s.Prepare(ctx, c, true)
		if err != nil {
			return err
		}
		if p.File == nil || p.Plan.State != "ready" || domain.Hash([]any{c.Arguments, p.File.RootIdentity, p.Plan.CatalogRevision, p.Plan.LocalRevision}) != r.evidence {
			return domain.Fail("PLAN_STALE", "The checkout changed.")
		}
		if err := record(p.Plan.ID); err != nil {
			return err
		}
		_, err = s.Apply(ctx, p.Plan.ID, c.RequestID, c.RequestDigest, c.WorkspaceID)
		return err
	case "clone":
		return s.applySetupClones(ctx, r)
	case "profile":
		run, err := s.RunRestoreProfileWithLimit(ctx, r.selectedProfile, r.evidence, r.NetworkLimit)
		r.PackBytes += run.PackBytes
		if saveErr := s.saveSetup(ctx, r.SetupRecord); saveErr != nil {
			return saveErr
		}
		if err != nil {
			return err
		}
		for _, item := range run.Items {
			if item.State != "succeeded" && item.State != "reused" {
				return domain.Fail("PARTIAL_FAILURE", "Review profile progress before resuming setup.")
			}
		}
	case "runtime":
		opts := EnvironmentOptions{Profiles: r.Profiles, Profile: r.Profile, Names: r.Names, Review: r.evidence}
		if r.Profile == "" && len(r.Profiles) == 0 {
			for _, item := range r.Items {
				opts.IDs = append(opts.IDs, item.ID)
			}
		}
		_, err := s.ApplyEnvironment(ctx, r.Workspace, opts, tools)
		return err
	default:
		return domain.Fail("PLAN_BLOCKED", "No setup action is pending.")
	}
	return nil
}

func (s *Store) SetupProgress(ctx context.Context, id string) (SetupRecord, error) {
	var state SetupRecord
	err := s.locked(ctx, false, func(root *os.Root) error {
		var err error
		state, err = readSetup(root, id)
		return err
	})
	return state, err
}
