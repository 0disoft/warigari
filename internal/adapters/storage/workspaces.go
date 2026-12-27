package storage

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"strings"
	"time"
	"warigari/internal/adapters/discovery"
	"warigari/internal/adapters/fileops"
	"warigari/internal/domain"
)

type Plan struct {
	Format                string           `json:"format"`
	Version               int              `json:"schemaVersion"`
	ID                    string           `json:"id"`
	DeviceID              string           `json:"deviceId"`
	WorkspaceID           string           `json:"workspaceId"`
	CreatedAt             string           `json:"createdAt"`
	State                 string           `json:"state"`
	CatalogRevision       string           `json:"catalogRevision"`
	LocalRevision         string           `json:"localStateRevision"`
	TargetCatalogRevision string           `json:"targetCatalogRevision"`
	TargetLocalRevision   string           `json:"targetLocalStateRevision"`
	Removal               any              `json:"removal"`
	Actions               []map[string]any `json:"actions"`
	Preconditions         []any            `json:"preconditions"`
	Conflicts             []any            `json:"conflicts"`
}
type WorkspacePlan struct {
	Format          string          `json:"format"`
	Version         int             `json:"schemaVersion"`
	Plan            Plan            `json:"plan"`
	Command         string          `json:"command"`
	Arguments       map[string]any  `json:"arguments"`
	RequestID       string          `json:"requestId"`
	RequestDigest   string          `json:"requestDigest"`
	BaseInitialized bool            `json:"baseInitialized"`
	RootEvidence    string          `json:"rootEvidence"`
	Draft           domain.Snapshot `json:"draft"`
	File            *FileDraft      `json:"file,omitempty"`
}
type Change struct {
	Command, WorkspaceID, RequestID, RequestDigest string
	Arguments                                      map[string]any
}

func (s *Store) derive(ctx context.Context, data *os.Root, base domain.Snapshot, change Change, id string, mappings *[]GitLabMapping) (domain.Snapshot, string, error) {
	target := domain.Clone(base)
	switch change.Command {
	case "scan.register":
		return s.deriveRegistration(ctx, data, base, change, mappings)
	case "workspace.create":
		name, _ := change.Arguments["name"].(string)
		root, _ := change.Arguments["root"].(string)
		if strings.TrimSpace(name) == "" {
			return target, "", domain.Fail("INVALID_ARGUMENT", "A workspace name is required.")
		}
		roots := []string{}
		for _, w := range target.Local.Workspaces {
			roots = append(roots, w.Root)
		}
		canonical, evidence, err := VerifyRoot(root, s.Directory, roots)
		if err != nil {
			return target, "", err
		}
		target.Catalog.Workspaces = append(target.Catalog.Workspaces, domain.Workspace{ID: id, Name: name, Scan: domain.Scan{Disabled: []string{}, Patterns: []string{}}, Categories: []domain.Category{}, Repositories: []domain.Repository{}})
		target.Local.Workspaces = append(target.Local.Workspaces, domain.LocalWorkspace{WorkspaceID: id, Root: canonical, Bindings: []domain.Binding{}, Diagnostics: []domain.Diagnostic{}})
		if target.Local.ActiveID == nil {
			target.Local.ActiveID = &id
		}
		target.Refresh()
		revision := target.CatalogRevision()
		_, local := target.Find(id)
		local.TargetRevision = &revision
		target.Refresh()
		return target, evidence, nil
	case "workspace.attach":
		w, local := target.Find(id)
		if w == nil {
			return target, "", domain.Fail("RESOURCE_NOT_FOUND", "Download this workspace catalog before assigning its local root.")
		}
		if local != nil {
			return target, "", domain.Fail("PATH_CONFLICT", "This workspace already has a local root. Use workspace set-root explicitly.")
		}
		others := []string{}
		for _, v := range target.Local.Workspaces {
			others = append(others, v.Root)
		}
		canonical, evidence, err := VerifyRoot(argString(change.Arguments, "root"), s.Directory, others)
		if err != nil {
			return target, "", err
		}
		revision := target.CatalogRevision()
		target.Local.Workspaces = append(target.Local.Workspaces, domain.LocalWorkspace{WorkspaceID: id, Root: canonical, TargetRevision: &revision, Bindings: []domain.Binding{}, Diagnostics: []domain.Diagnostic{}})
		if target.Local.ActiveID == nil {
			target.Local.ActiveID = &id
		}
		target.Refresh()
		return target, evidence, nil
	case "workspace.select":
		w, local := target.Find(id)
		if w == nil || local == nil {
			return target, "", domain.Fail("RESOURCE_NOT_FOUND", "The workspace is not configured on this device.")
		}
		target.Local.ActiveID = &id
		target.Refresh()
		return target, "", nil
	case "workspace.set-root":
		w, local := target.Find(id)
		if w == nil || local == nil {
			return target, "", domain.Fail("RESOURCE_NOT_FOUND", "The workspace is not configured on this device.")
		}
		root, _ := change.Arguments["root"].(string)
		roots := []string{}
		for _, other := range target.Local.Workspaces {
			if other.WorkspaceID != id {
				roots = append(roots, other.Root)
			}
		}
		canonical, evidence, err := VerifyRoot(root, s.Directory, roots)
		if err != nil {
			return target, "", err
		}
		if canonical != local.Root && len(local.Bindings) > 0 {
			confirmed, _ := change.Arguments["reconcileBindings"].(bool)
			if !confirmed {
				return target, "", domain.Fail("USER_SELECTION_REQUIRED", "This workspace has bound folders. Explicitly select reconcileBindings to verify the same directories at the new root; no folders are moved.")
			}
			root, err := os.OpenRoot(canonical)
			if err != nil {
				return target, "", err
			}
			defer root.Close()
			observations := []string{evidence}
			for _, b := range local.Bindings {
				if err := fileops.Relative(b.ActualPath, false); err != nil {
					return target, "", err
				}
				id, e := fileops.ID(root, b.ActualPath)
				observed, inspectErr := discovery.Observe(ctx, root, b.ActualPath)
				if e != nil || inspectErr != nil || !matchesNativeDirectoryIdentity(&b, id) || observed.Kind != b.Kind {
					return target, "", domain.Fail("BINDING_AMBIGUOUS", "A binding does not identify the same directory at the new root. Existing bindings were preserved.")
				}
				if b.Kind == "repository" && !b.Orphaned {
					repository := editRepo(w, b.EntityID)
					if repository == nil {
						return target, "", domain.Fail("BINDING_AMBIGUOUS", "The repository identity differs at the proposed root.")
					}
					gitlab, err := gitLabForRepository(data, *repository)
					if err != nil {
						return target, "", err
					}
					if !observedRemoteMatches(observed, *repository, gitlab) {
						return target, "", domain.Fail("BINDING_AMBIGUOUS", "The repository identity differs at the proposed root.")
					}
				}
				observations = append(observations, b.EntityID, id, observed.Evidence)
			}
			evidence = domain.Hash(observations)
		}
		local.Root = canonical
		target.Refresh()
		return target, evidence, nil
	default:
		return target, "", domain.Fail("FEATURE_UNAVAILABLE", "This workspace operation is not available.")
	}
}

func (s *Store) plans(root *os.Root) ([]WorkspacePlan, error) {
	result := []WorkspacePlan{}
	if root == nil {
		return result, nil
	}
	entries, err := list(root, "plans")
	if errors.Is(err, os.ErrNotExist) {
		return result, nil
	}
	if err != nil {
		return nil, domain.Fail("IO_FAILED", "Saved plans cannot be read.")
	}
	for _, entry := range entries {
		if !planFile.MatchString(entry.Name()) {
			continue
		}
		data, err := read(root, "plans/"+entry.Name())
		if err != nil {
			return nil, domain.Fail("IO_FAILED", "A saved plan is unreadable.")
		}
		if err := s.checkDocument("workspace-plan", data); err != nil {
			return nil, err
		}
		var plan WorkspacePlan
		_ = json.Unmarshal(data, &plan)
		draft, _ := domain.Encode(plan.Draft)
		if _, err := s.snapshot(draft); err != nil {
			return nil, err
		}
		if err := s.Validator.CheckTyped("plan", plan.Plan, nil); err != nil {
			return nil, err
		}
		if plan.Command == "trash.restore" && plan.File != nil && (plan.Plan.State == "blocked" || plan.Plan.State == "cancelled") {
			// Older restore resolutions copied these fields without using them.
			// Keep the non-executable plan available for resolution or cancellation.
			delete(plan.Arguments, "relativePath")
			delete(plan.Arguments, "name")
			delete(plan.Arguments, "parentId")
		}
		request := map[string]any{"apiVersion": 1, "requestId": plan.RequestID, "command": plan.Command, "mode": "plan", "arguments": plan.Arguments}
		if plan.Command != "workspace.create" {
			request["workspaceId"] = plan.Plan.WorkspaceID
		}
		if err := s.Validator.Check("request", request, nil); err != nil {
			return nil, err
		}
		if plan.Plan.ID+".json" != entry.Name() {
			return nil, domain.Fail("SCHEMA_INVALID", "A saved plan ID does not match its file.")
		}
		result = append(result, plan)
	}
	return result, nil
}
func (s *Store) receiptByRequest(root *os.Root, snapshot domain.Snapshot, id, digest string) (*domain.Receipt, error) {
	r, err := s.findReceipt(root, snapshot, id)
	if err != nil || r == nil {
		return r, err
	}
	if r.RequestDigest != digest {
		return nil, domain.Fail("REQUEST_ID_REUSED", "This request ID was already used with different input.")
	}
	if r.Reverted {
		return nil, domain.Fail("USER_SELECTION_REQUIRED", "This request predates an explicit recovery. Review the restored state and use a new request ID.")
	}
	return r, nil
}

func (s *Store) recordPlanReplay(root *os.Root, view View, receipt domain.Receipt, requestID, digest, recoveryMessage string) (domain.Receipt, error) {
	if receipt.Reverted {
		return domain.Receipt{}, domain.Fail("PLAN_BLOCKED", recoveryMessage)
	}
	receipt.RequestID = requestID
	receipt.RequestDigest = digest
	target := domain.Clone(view.Snapshot)
	if err := s.addReceipt(root, &target, receipt); err != nil {
		return domain.Receipt{}, err
	}
	if err := s.commit(root, view, target); err != nil {
		return domain.Receipt{}, err
	}
	return receipt, nil
}

func (s *Store) prepare(ctx context.Context, root *os.Root, view View, plans []WorkspacePlan, change Change, persist bool) (WorkspacePlan, error) {
	if err := s.guardOperations(root, change.WorkspaceID); err != nil {
		return WorkspacePlan{}, err
	}
	if receipt, err := s.receiptByRequest(root, view.Snapshot, change.RequestID, change.RequestDigest); err != nil {
		return WorkspacePlan{}, err
	} else if receipt != nil {
		return WorkspacePlan{}, domain.Fail("REQUEST_ID_REUSED", "This request has already committed. Query the workspace list or reuse the execution request.")
	}
	for _, plan := range plans {
		if plan.RequestID == change.RequestID {
			if plan.RequestDigest != change.RequestDigest {
				return WorkspacePlan{}, domain.Fail("REQUEST_ID_REUSED", "This request ID belongs to another plan.")
			}
			return plan, nil
		}
	}
	if fileCommand(change.Command) {
		return s.prepareFiles(ctx, root, view, change, persist, nil)
	}
	base := view.Snapshot
	if !view.Initialized {
		id, err := s.Seed(root, persist)
		if err != nil {
			return WorkspacePlan{}, err
		}
		base = domain.Empty(id)
	}
	id := change.WorkspaceID
	if change.Command == "workspace.create" {
		id = domain.ID("ws")
	}
	target, evidence, err := s.derive(ctx, root, base, change, id, nil)
	if err != nil {
		return WorkspacePlan{}, err
	}
	actions := metadataActions(base, target)
	target.Receipts = []domain.Receipt{}
	target.ReceiptIndex = ""
	draft, _ := domain.Encode(target)
	if _, err := s.snapshot(draft); err != nil {
		return WorkspacePlan{}, err
	}
	plan := WorkspacePlan{"warigari.workspace-plan", 1, Plan{Format: "warigari.plan", Version: 1, ID: domain.ID("plan"), DeviceID: base.Local.DeviceID, WorkspaceID: id, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano), State: "ready", CatalogRevision: base.CatalogRevision(), LocalRevision: base.Local.Revision, TargetCatalogRevision: target.CatalogRevision(), TargetLocalRevision: target.Local.Revision, Actions: actions, Preconditions: []any{}, Conflicts: []any{}}, change.Command, change.Arguments, change.RequestID, change.RequestDigest, view.Initialized, evidence, target, nil}
	if err := s.Validator.CheckTyped("plan", plan.Plan, nil); err != nil {
		return plan, err
	}
	if persist {
		if err := directory(root, "plans"); err != nil {
			return plan, err
		}
		data, _ := domain.Encode(plan)
		if err := atomic(root, "plans/"+plan.Plan.ID+".json", data); err != nil {
			return plan, err
		}
	}
	return plan, nil
}
func (s *Store) Prepare(ctx context.Context, change Change, persist bool) (WorkspacePlan, error) {
	var result WorkspacePlan
	err := s.locked(ctx, persist, func(root *os.Root) error {
		view, err := s.loadBase(root, false)
		if err != nil {
			return err
		}
		plans, err := s.plans(root)
		if err != nil {
			return err
		}
		result, err = s.prepare(ctx, root, view, plans, change, persist)
		return err
	})
	return result, err
}

func (s *Store) apply(ctx context.Context, root *os.Root, view View, plan WorkspacePlan, requestID, digest string) (domain.Receipt, error) {
	_, changesPlacement := plan.Arguments["directoryName"]
	fileMutation := plan.File != nil && (plan.Command != "repo.edit" || changesPlacement)
	if err := requireApprovedJob(ctx, view.Snapshot.Catalog.Version == 2 && fileMutation); err != nil {
		return domain.Receipt{}, err
	}
	if plan.File != nil {
		return s.applyFiles(ctx, root, view, plan, requestID, digest)
	}
	if err := s.guardOperations(root, plan.Plan.WorkspaceID); err != nil {
		return domain.Receipt{}, err
	}
	if r, err := s.receiptByRequest(root, view.Snapshot, requestID, digest); err != nil {
		return domain.Receipt{}, err
	} else if r != nil {
		return *r, nil
	}
	if r, err := s.findReceipt(root, view.Snapshot, plan.Plan.ID); err != nil {
		return domain.Receipt{}, err
	} else if r != nil {
		return s.recordPlanReplay(root, view, *r, requestID, digest, "This plan was superseded by recovery.")
	}
	if plan.Plan.State != "ready" {
		return domain.Receipt{}, domain.Fail("PLAN_BLOCKED", "This plan cannot be applied.")
	}
	base := view.Snapshot
	if !view.Initialized {
		device, err := s.Seed(root, true)
		if err != nil {
			return domain.Receipt{}, err
		}
		base = domain.Empty(device)
	}
	if base.Local.DeviceID != plan.Plan.DeviceID {
		return domain.Receipt{}, domain.Fail("PLAN_DEVICE_MISMATCH", "This plan belongs to another device.")
	}
	if view.Initialized != plan.BaseInitialized || base.CatalogRevision() != plan.Plan.CatalogRevision || base.Local.Revision != plan.Plan.LocalRevision {
		return domain.Receipt{}, domain.Fail("PLAN_STALE", "The workspace state changed. Create a fresh plan.")
	}
	change := Change{Command: plan.Command, WorkspaceID: plan.Plan.WorkspaceID, Arguments: plan.Arguments}
	var mappings []GitLabMapping
	target, evidence, err := s.derive(ctx, root, base, change, plan.Plan.WorkspaceID, &mappings)
	if err != nil {
		return domain.Receipt{}, err
	}
	if evidence != plan.RootEvidence || target.CatalogRevision() != plan.Plan.TargetCatalogRevision || target.Local.Revision != plan.Plan.TargetLocalRevision || domain.Hash(plan.Draft.Catalog.Canonical()) != plan.Plan.TargetCatalogRevision || domain.Hash(plan.Draft.Local.Canonical()) != domain.Hash(target.Local.Canonical()) {
		return domain.Receipt{}, domain.Fail("PLAN_STALE", "The staged draft or root identity changed. No project folders were moved.")
	}
	if domain.Hash(plan.Plan.Actions) != domain.Hash(metadataActions(base, target)) || len(plan.Plan.Preconditions) != 0 || len(plan.Plan.Conflicts) != 0 || plan.Plan.Removal != nil {
		return domain.Receipt{}, domain.Fail("PLAN_BLOCKED", "The saved actions differ from the validated metadata change.")
	}
	receipt := domain.Receipt{PlanID: plan.Plan.ID, RequestID: requestID, RequestDigest: digest, Command: plan.Command, WorkspaceID: plan.Plan.WorkspaceID, CatalogRevision: target.CatalogRevision(), LocalRevision: target.Local.Revision}
	// Mapping IDs are new and invisible until this catalog commit. Write them
	// first so recovery can never publish a GitLab registration without its mapping.
	for _, mapping := range mappings {
		if err := writeGitLabMapping(root, mapping); err != nil {
			return domain.Receipt{}, err
		}
	}
	if err := s.addReceipt(root, &target, receipt); err != nil {
		return domain.Receipt{}, err
	}
	if err := s.commit(root, view, target); err != nil {
		return domain.Receipt{}, err
	}
	return receipt, nil
}

func (s *Store) Execute(ctx context.Context, change Change) (domain.Receipt, error) {
	if change.Command == "trash.purge" {
		return domain.Receipt{}, domain.Fail("USER_SELECTION_REQUIRED", "Review and explicitly apply a saved purge plan.")
	}
	var receipt domain.Receipt
	err := s.locked(ctx, true, func(root *os.Root) error {
		view, err := s.load(root, true)
		if err != nil {
			return err
		}
		if r, err := s.receiptByRequest(root, view.Snapshot, change.RequestID, change.RequestDigest); err != nil {
			return err
		} else if r != nil {
			receipt = *r
			return nil
		}
		ops, e := s.operations(root)
		if e != nil {
			return e
		}
		for _, op := range ops {
			if op.RequestID == change.RequestID {
				if op.RequestDigest != change.RequestDigest {
					return domain.Fail("REQUEST_ID_REUSED", "This request ID belongs to another file operation.")
				}
				return operationError(op, domain.Fail("INTERRUPTED", "This execution already has a journal. Inspect and resume its recorded operation explicitly."))
			}
		}
		plans, err := s.plans(root)
		if err != nil {
			return err
		}
		plan, err := s.prepare(ctx, root, view, plans, change, true)
		if err != nil {
			return err
		}
		receipt, err = s.apply(ctx, root, view, plan, change.RequestID, change.RequestDigest)
		return err
	})
	return receipt, err
}
func (s *Store) Apply(ctx context.Context, planID, requestID, digest string, workspaceIDs ...string) (domain.Receipt, error) {
	var receipt domain.Receipt
	err := s.locked(ctx, true, func(root *os.Root) error {
		view, err := s.load(root, true)
		if err != nil {
			return err
		}
		plans, err := s.plans(root)
		if err != nil {
			return err
		}
		for _, plan := range plans {
			if plan.Plan.ID == planID {
				if len(workspaceIDs) > 0 && workspaceIDs[0] != "" && workspaceIDs[0] != plan.Plan.WorkspaceID {
					return domain.Fail("PLAN_BLOCKED", "The explicit workspace does not match this plan.")
				}
				receipt, err = s.apply(ctx, root, view, plan, requestID, digest)
				return err
			}
		}
		return domain.Fail("RESOURCE_NOT_FOUND", "The plan was not found.")
	})
	return receipt, err
}

func (s *Store) Cancel(ctx context.Context, planID string, workspaceIDs ...string) error {
	return s.locked(ctx, true, func(root *os.Root) error {
		view, err := s.load(root, true)
		if err != nil {
			return err
		}
		if receipt, err := s.findReceipt(root, view.Snapshot, planID); err != nil {
			return err
		} else if receipt != nil {
			return domain.Fail("PLAN_BLOCKED", "An applied plan cannot be cancelled.")
		}
		ops, err := s.operations(root)
		if err != nil {
			return err
		}
		for _, op := range ops {
			if op.Operation.PlanID == planID {
				return domain.Fail("PLAN_BLOCKED", "This plan already has file-operation evidence. Use operation cancel to stop further work.")
			}
		}
		plans, err := s.plans(root)
		if err != nil {
			return err
		}
		for _, plan := range plans {
			if plan.Plan.ID != planID {
				continue
			}
			if len(workspaceIDs) > 0 && workspaceIDs[0] != "" && workspaceIDs[0] != plan.Plan.WorkspaceID {
				return domain.Fail("PLAN_BLOCKED", "The explicit workspace does not match this plan.")
			}
			plan.Plan.State = "cancelled"
			data, _ := domain.Encode(plan)
			return atomic(root, "plans/"+planID+".json", data)
		}
		return domain.Fail("RESOURCE_NOT_FOUND", "The plan was not found.")
	})
}
func (s *Store) Plans(ctx context.Context) ([]WorkspacePlan, error) {
	var plans []WorkspacePlan
	err := s.locked(ctx, false, func(root *os.Root) error {
		view, err := s.load(root, true)
		if err != nil {
			return err
		}
		plans, err = s.plans(root)
		if err != nil {
			return err
		}
		for i := range plans {
			if receipt, err := s.findReceipt(root, view.Snapshot, plans[i].Plan.ID); err != nil {
				return err
			} else if receipt != nil {
				plans[i].Plan.State = "applied"
			}
		}
		return nil
	})
	if plans == nil {
		plans = []WorkspacePlan{}
	}
	return plans, err
}

var planFile = regexpPlan()

func regexpPlan() *regexp.Regexp {
	return regexp.MustCompile(`^plan_[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}\.json$`)
}

func metadataActions(base, target domain.Snapshot) []map[string]any {
	actions := []map[string]any{}
	if target.CatalogRevision() != base.CatalogRevision() {
		actions = append(actions, map[string]any{"id": "act_1", "kind": "catalog-write", "dependsOn": []string{}, "targetRevision": target.CatalogRevision()})
	}
	deps := []string{}
	if len(actions) > 0 {
		deps = []string{"act_1"}
	}
	actionID := "act_1"
	if len(actions) > 0 {
		actionID = "act_2"
	}
	actions = append(actions, map[string]any{"id": actionID, "kind": "local-state-write", "dependsOn": deps, "targetStateRevision": target.Local.Revision})
	return actions
}
