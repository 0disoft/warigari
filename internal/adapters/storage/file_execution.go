package storage

import (
	"context"
	"errors"
	"maps"
	"os"
	"path"
	"strings"
	"time"
	"warigari/internal/adapters/discovery"
	"warigari/internal/adapters/fileops"
	"warigari/internal/adapters/gitremote"
	"warigari/internal/domain"
)

func (s *Store) internalDirectory(root *os.Root, name string) error {
	for _, part := range []string{".warigari", path.Dir(name), name} {
		if part == "." {
			continue
		}
		if err := discovery.NoLinks(root, part, true); err == nil {
			continue
		} else if !errors.Is(err, os.ErrNotExist) {
			return domain.Fail("PATH_INVALID", "The reserved recovery area is linked or unreadable.")
		}
		if err := root.MkdirAll(part, 0700); err != nil {
			return err
		}
		if err := discovery.NoLinks(root, part, true); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) applyFiles(ctx context.Context, root *os.Root, view View, plan WorkspacePlan, requestID, digest string) (domain.Receipt, error) {
	if r, err := s.receiptByRequest(root, view.Snapshot, requestID, digest); err != nil {
		return domain.Receipt{}, err
	} else if r != nil {
		return *r, nil
	}
	if r, err := s.findReceipt(root, view.Snapshot, plan.Plan.ID); err != nil {
		return domain.Receipt{}, err
	} else if r != nil {
		if err := s.guardOperations(root, plan.Plan.WorkspaceID); err != nil {
			return domain.Receipt{}, err
		}
		return s.recordPlanReplay(root, view, *r, requestID, digest, "Recovery superseded this plan.")
	}
	ops, err := s.operations(root)
	if err != nil {
		return domain.Receipt{}, err
	}
	for _, op := range ops {
		if op.Operation.PlanID == plan.Plan.ID || op.RequestID == requestID {
			if op.RequestID == requestID && op.RequestDigest != digest {
				return domain.Receipt{}, domain.Fail("REQUEST_ID_REUSED", "This request belongs to another file operation.")
			}
			if op.Operation.State == "cancelled" {
				return domain.Receipt{}, cancelledFileOperation(op)
			}
			return domain.Receipt{}, operationError(op, domain.Fail("INTERRUPTED", "Inspect the recorded operation and resume it explicitly."))
		}
	}
	if err = s.guardOperations(root, plan.Plan.WorkspaceID); err != nil {
		return domain.Receipt{}, err
	}
	if plan.Plan.State != "ready" {
		return domain.Receipt{}, domain.Fail("PLAN_BLOCKED", "Resolve the blocked plan before applying it.")
	}
	if plan.Plan.DeviceID != view.Snapshot.Local.DeviceID {
		return domain.Receipt{}, domain.Fail("PLAN_DEVICE_MISMATCH", "This plan belongs to another device.")
	}
	if plan.Plan.CatalogRevision != view.Snapshot.CatalogRevision() || plan.Plan.LocalRevision != view.Snapshot.Local.Revision {
		return domain.Receipt{}, domain.Fail("PLAN_STALE", "Settings changed. Create a fresh file plan.")
	}
	fresh, err := s.prepareFiles(ctx, root, view, Change{Command: plan.Command, WorkspaceID: plan.Plan.WorkspaceID, Arguments: plan.Arguments}, false, plan.File)
	if err != nil {
		return domain.Receipt{}, err
	}
	if fresh.Plan.State != "ready" || domain.Hash(fresh.File) != domain.Hash(plan.File) || domain.Hash(fresh.Plan.Actions) != domain.Hash(plan.Plan.Actions) || domain.Hash(fresh.Plan.Preconditions) != domain.Hash(plan.Plan.Preconditions) || fresh.Draft.CatalogRevision() != plan.Draft.CatalogRevision() || fresh.Draft.Local.Revision != plan.Draft.Local.Revision {
		return domain.Receipt{}, domain.Fail("PLAN_STALE", "File observations, actions, or staged metadata changed. Create a fresh plan.")
	}
	op := FileOperation{Format: "warigari.file-operation", Version: 1, Operation: Operation{Format: "warigari.operation", Version: 1, ID: plan.File.OperationID, PlanID: plan.Plan.ID, DeviceID: plan.Plan.DeviceID, WorkspaceID: plan.Plan.WorkspaceID, State: "running", Started: time.Now().UTC().Format(time.RFC3339Nano), Selected: []string{}, Entries: []OperationEntry{}, Errors: []domain.Diagnostic{}}, Plan: plan, Base: snapshotForPlan(view.Snapshot), RequestID: requestID, RequestDigest: digest, Steps: domain.Clone(plan.File.Steps), Pending: -1, Accepted: []string{*view.Digest}, Parents: domain.Clone(plan.File.Parents)}
	for _, step := range op.Steps {
		if !hasID(op.Operation.Selected, step.EntityID) {
			op.Operation.Selected = append(op.Operation.Selected, step.EntityID)
		}
	}
	workspace, err := s.workspaceForOperation(op, view.Snapshot)
	if err != nil {
		return domain.Receipt{}, err
	}
	defer workspace.Close()
	for i := range op.Steps {
		step := &op.Steps[i]
		if step.Kind == "mkdir" {
			parent := ".warigari/staging/" + op.Operation.ID
			if err = s.internalDirectory(workspace, parent); err != nil {
				return domain.Receipt{}, err
			}
			step.From = parent + "/" + step.EntityID
			if err = workspace.Mkdir(step.From, 0700); err != nil {
				return domain.Receipt{}, err
			}
			observation, e := fileops.Inspect(ctx, workspace, step.From)
			if e != nil {
				return domain.Receipt{}, e
			}
			step.Identity = observation.Identity
			step.Evidence = observation.Evidence
		}
		if strings.HasPrefix(step.To, ".warigari/") {
			if err = s.internalDirectory(workspace, path.Dir(step.To)); err != nil {
				return domain.Receipt{}, err
			}
		}
	}
	plannedParents := make(map[string]bool)
	for _, step := range op.Steps {
		for _, p := range []string{path.Dir(step.From), path.Dir(step.To)} {
			if plannedParents[p] {
				continue
			}
			actual, e := fileops.ID(workspace, p)
			if e != nil {
				return domain.Receipt{}, e
			}
			if expected, ok := op.Parents[p]; ok && actual != expected {
				return domain.Receipt{}, domain.Fail("PLAN_STALE", "A file parent changed during execution setup.")
			}
			op.Parents[p] = actual
		}
		if step.Kind == "mkdir" {
			plannedParents[step.To] = true
		}
	}

	if err = s.saveOperation(root, op); err != nil {
		return domain.Receipt{}, err
	}
	if s.Fault != nil {
		if err = s.Fault("file-intent"); err != nil {
			return domain.Receipt{}, operationError(op, err)
		}
	}
	return s.runOperation(ctx, root, view, &op)
}

func (s *Store) runOperation(ctx context.Context, root *os.Root, view View, op *FileOperation) (domain.Receipt, error) {
	if op.Operation.State == "cancelled" {
		return domain.Receipt{}, cancelledFileOperation(*op)
	}
	if op.Operation.DeviceID != view.Snapshot.Local.DeviceID {
		return domain.Receipt{}, domain.Fail("PLAN_DEVICE_MISMATCH", "This operation belongs to another device.")
	}
	workspace, err := s.workspaceForOperation(*op, view.Snapshot)
	if err != nil {
		return domain.Receipt{}, operationError(*op, err)
	}
	defer workspace.Close()
	recordFailure := func(fault *domain.Fault) (domain.Receipt, error) {
		op.Operation.Errors = []domain.Diagnostic{{Code: fault.Code, Message: fault.Message}}
		if saveErr := s.saveOperation(root, *op); saveErr != nil {
			problem := gitProblem(saveErr)
			message := fault.Message + " Could not save the failure to the operation journal (" + problem.Code + "). " + problem.Message
			return domain.Receipt{}, operationError(*op, domain.Fail(fault.Code, message))
		}
		return domain.Receipt{}, operationError(*op, fault)
	}
	stop := func(cause error) (domain.Receipt, error) {
		op.Operation.State = "interrupted"
		now := time.Now().UTC().Format(time.RFC3339Nano)
		op.Operation.Finished = &now
		var fault *domain.Fault
		if !errors.As(cause, &fault) {
			fault = &domain.Fault{Code: "IO_FAILED", Message: "File work stopped; inspect and resume the recorded operation."}
		}
		return recordFailure(fault)
	}
	if err = s.inferStep(workspace, op); err != nil {
		return stop(err)
	}
	anyDone := false
	for _, step := range op.Steps {
		if step.Done {
			anyDone = true
		}
	}
	inspect := op.Plan.File.inspect
	if op.Plan.Command == "repo.bind" {
		inspect = fileops.InspectBinding
	}
	if !anyDone {
		if op.Plan.Command == "repo.bind" {
			if expected := argString(op.Plan.Arguments, "expectedRemote"); expected != "" {
				w, _ := view.Snapshot.Find(op.Plan.Plan.WorkspaceID)
				if w == nil {
					return stop(domain.Fail("PLAN_STALE", "The restore workspace is no longer registered."))
				}
				repo := editRepo(w, argString(op.Plan.Arguments, "repositoryId"))
				if repo == nil {
					return stop(domain.Fail("PLAN_STALE", "The restore repository is no longer registered."))
				}
				gitlab, err := gitLabForRepository(root, *repo)
				if err != nil {
					return stop(err)
				}
				if expected != gitremote.Key(repo.GitHub, gitlab) {
					return stop(domain.Fail("PLAN_STALE", "The registered remote changed after the restore review."))
				}
			}
			if commit := argString(op.Plan.Arguments, "expectedCommit"); commit != "" {
				if err := s.verifyCheckoutCommit(ctx, workspace, argString(op.Plan.Arguments, "relativePath"), commit); err != nil {
					return stop(err)
				}
			}
		}
		for _, check := range op.Plan.File.Checks {
			observed, e := inspect(ctx, workspace, check.Path)
			if e != nil || observed.Identity != check.Identity || observed.Evidence != check.Evidence {
				return stop(domain.Fail("PLAN_STALE", "A source changed before file work began."))
			}
		}
	}
	view, err = s.publishCheckpoint(root, view, op)
	if err != nil {
		return stop(err)
	}
	op.Operation.State = "running"
	op.Operation.Finished = nil
	parents := maps.Clone(op.Parents)
	for index := range op.Steps {
		step := &op.Steps[index]
		if step.Done {
			if step.Kind == "mkdir" {
				parents[step.To] = step.Identity
			}
			continue
		}
		if ctx.Err() != nil {
			return stop(domain.Fail("CANCELLED", "File work was cancelled; completed actions remain recorded."))
		}
		for p, identity := range parents {
			actual, e := fileops.ID(workspace, p)
			if e != nil || actual != identity {
				return stop(domain.Fail("PLAN_STALE", "A recorded parent directory changed or became linked."))
			}
		}
		before, after := "before-file-move", "after-file-move"
		if step.Kind == "purge" {
			before, after = "before-file-purge", "after-file-purge"
		} else {
			observation, e := inspect(ctx, workspace, step.From)
			if e != nil {
				return stop(e)
			}
			if observation.Identity != step.Identity || observation.Evidence != step.Evidence {
				return stop(domain.Fail("PLAN_STALE", "The source tree changed after planning."))
			}
		}
		op.Pending = index
		s.event(op, index, "intent", step.From)
		if err = s.saveOperation(root, *op); err != nil {
			return stop(err)
		}
		if s.Fault != nil {
			if err = s.Fault(before); err != nil {
				return stop(err)
			}
		}
		if op.Plan.Command == "trash.purge" {
			current, e := fileops.ReviewTree(ctx, workspace, step.From)
			if e != nil {
				return stop(e)
			}
			// Only an interrupted staged deletion may have fewer entries.
			if !op.PurgeStarted && len(current) != len(op.Plan.File.Manifest) {
				return stop(domain.Fail("PLAN_STALE", "The quarantine contents changed."))
			}
			for key, value := range current {
				if op.Plan.File.Manifest[key] != value {
					return stop(domain.Fail("PLAN_STALE", "The quarantine contents changed."))
				}
			}
		}
		if step.Kind == "purge" {
			if index != 1 || !op.Steps[0].Done || op.Steps[0].Kind != "discard" ||
				step.From != checkoutDeletionPath(op.Operation.ID, step.EntityID) {
				return stop(domain.Fail("PRECONDITION_FAILED", "Only this operation's staged checkout can be deleted."))
			}
			if op.Plan.Command == "trash.purge" && !op.PurgeStarted {
				op.PurgeStarted = true
				if err = s.saveOperation(root, *op); err != nil {
					op.PurgeStarted = false
					return stop(err)
				}
				if s.Fault != nil {
					if err = s.Fault("purge-authorized"); err != nil {
						return stop(err)
					}
				}
			}
			err = fileops.PurgeReviewed(ctx, workspace, step.From, parents[path.Dir(step.From)], step.Identity, op.Plan.File.Manifest)
		} else {
			err = fileops.Move(workspace, step.From, step.To, step.Identity, parents)
		}
		if err != nil {
			if !anyDone && index == 0 {
				if actual, idErr := fileops.ID(workspace, step.From); idErr == nil && actual == step.Identity {
					op.Operation.State = "failed"
					op.Pending = -1
					now := time.Now().UTC().Format(time.RFC3339Nano)
					op.Operation.Finished = &now
					var fault *domain.Fault
					if !errors.As(err, &fault) {
						fault = &domain.Fault{Code: "IO_FAILED", Message: "File work failed before moving the folder."}
					}
					s.event(op, index, "failed", step.From)
					return recordFailure(fault)
				}
			}
			return stop(err)
		}
		if s.Fault != nil {
			if err = s.Fault(after); err != nil {
				return stop(err)
			}
		}
		step.Done = true
		if step.Kind == "mkdir" {
			parents[step.To] = step.Identity
		}
		op.Pending = -1
		actual := step.To
		if step.Kind == "purge" {
			actual = ""
		}
		s.event(op, index, "succeeded", actual)
		if err = s.saveOperation(root, *op); err != nil {
			return stop(err)
		}
		view, err = s.publishCheckpoint(root, view, op)
		if err != nil {
			return stop(err)
		}
		if s.Fault != nil {
			if err = s.Fault("after-file-checkpoint"); err != nil {
				return stop(err)
			}
		}
	}
	// No filesystem step is repeated to repair a lost metadata-publication reply.
	receipt := domain.Receipt{PlanID: op.Plan.Plan.ID, RequestID: op.RequestID, RequestDigest: op.RequestDigest, Command: op.Plan.Command, WorkspaceID: op.Plan.Plan.WorkspaceID, CatalogRevision: view.Snapshot.CatalogRevision(), LocalRevision: view.Snapshot.Local.Revision, OperationID: op.Operation.ID, ProjectFilesChanged: len(op.Steps) > 0}
	target := domain.Clone(view.Snapshot)
	if err = s.addReceipt(root, &target, receipt); err != nil {
		return stop(err)
	}
	target.Refresh()
	hash := domain.Hash(target)
	if !hasID(op.Accepted, hash) {
		op.Accepted = append(op.Accepted, hash)
	}
	for _, action := range op.Plan.Plan.Actions {
		if actionState(*op, action["id"].(string)) != "succeeded" {
			s.actionEvent(op, action["id"].(string), "intent", "")
		}
	}
	if err = s.saveOperation(root, *op); err != nil {
		return stop(err)
	}
	if err = s.commit(root, view, target); err != nil {
		return stop(err)
	}
	for _, action := range op.Plan.Plan.Actions {
		if actionState(*op, action["id"].(string)) != "succeeded" {
			s.actionEvent(op, action["id"].(string), "succeeded", "")
		}
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	op.Operation.State = "succeeded"
	op.Operation.Finished = &now
	op.Operation.Errors = []domain.Diagnostic{}
	if err = s.saveOperation(root, *op); err != nil {
		return domain.Receipt{}, operationError(*op, err)
	}
	return receipt, nil
}
