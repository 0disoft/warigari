package storage

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/gofrs/flock"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"syscall"
	"time"
	"warigari/internal/domain"
)

func (s *Store) syncOperations(root *os.Root) ([]SyncOperation, error) {
	out := []SyncOperation{}
	if root == nil {
		return out, nil
	}
	entries, e := list(root, "sync-operations")
	if errors.Is(e, os.ErrNotExist) {
		return out, nil
	}
	if e != nil {
		return nil, e
	}
	s.syncValidationMu.Lock()
	defer s.syncValidationMu.Unlock()
	validated := make(map[string][32]byte)
	for _, entry := range entries {
		name := entry.Name()
		if !operationFile.MatchString(name) {
			continue
		}
		raw, err := read(root, "sync-operations/"+name)
		if err != nil {
			return nil, err
		}
		digest := sha256.Sum256(raw)
		id := strings.TrimSuffix(name, ".json")
		previous, known := s.syncValidated[id]
		op, err := s.decodeSyncOperation(raw, id, known && previous == digest)
		if err != nil {
			return nil, err
		}
		if op.State != "running" && op.State != "interrupted" {
			validated[id] = digest
		}
		out = append(out, op)
	}
	s.syncValidated = validated
	return out, nil
}

// decodeSyncOperation may reuse validation only for identical journal bytes and identity.
func (s *Store) decodeSyncOperation(raw []byte, id string, validated bool) (SyncOperation, error) {
	var op SyncOperation
	if !validated {
		if err := s.checkDocument("sync-operation", raw); err != nil {
			return op, err
		}
	}
	if err := json.Unmarshal(raw, &op); err != nil {
		return op, domain.Fail("SCHEMA_INVALID", "The sync operation could not be decoded.")
	}
	if validated {
		return op, nil
	}
	if op.ID != id {
		return op, domain.Fail("SCHEMA_INVALID", "Sync operation identity does not match its filename.")
	}
	if err := s.validateSyncPlan(op.Plan); err != nil {
		return op, err
	}
	if op.State == "succeeded" && !op.Accepted {
		return op, domain.Fail("SCHEMA_INVALID", "Successful catalog transfer is missing its acceptance evidence.")
	}
	return op, nil
}

func (s *Store) syncCancellationRequested(ctx context.Context, id string) (bool, error) {
	name := id + ".json"
	if !operationFile.MatchString(name) {
		return false, domain.Fail("SCHEMA_INVALID", "Invalid sync operation identity.")
	}
	var raw []byte
	e := s.locked(ctx, false, func(root *os.Root) error {
		if root == nil {
			return domain.Fail("RESOURCE_NOT_FOUND", "The original sync operation is unavailable.")
		}
		info, e := root.Lstat("sync-operations")
		if e != nil {
			return e
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return domain.Fail("IO_FAILED", "A private metadata directory cannot be a link.")
		}
		raw, e = read(root, "sync-operations/"+name)
		return e
	})
	if e != nil {
		return false, syncCancellationCheckError("read", e)
	}
	// Validation can rebuild a large catalog comparison. Release the metadata
	// lock before inspecting these journal bytes.
	op, e := s.decodeSyncOperation(raw, id, false)
	if e != nil {
		return false, syncCancellationCheckError("validate", e)
	}
	return op.Cancel, nil
}

// Retain the OS cause without logging paths from errors such as os.PathError.
func syncCancellationCheckError(stage string, err error) error {
	problem := gitProblem(err)
	var errno syscall.Errno
	if errors.Is(err, os.ErrNotExist) {
		problem.Code = "RESOURCE_NOT_FOUND"
		problem.Message = "The sync operation record or its directory was not found."
	} else if errors.As(err, &errno) {
		problem.Message = errno.Error()
	}
	return domain.Fail(problem.Code, fmt.Sprintf("Could not %s the catalog cancellation record. %s", stage, problem.Message))
}

func watchSyncCancellation(ctx context.Context, cancel context.CancelCauseFunc, check func(context.Context) (bool, error)) {
	watchOperationCancellation(ctx, cancel, check, domain.Fail("CANCELLED", "The catalog transfer was explicitly stopped."))
}

func watchOperationCancellation(ctx context.Context, cancel context.CancelCauseFunc, check func(context.Context) (bool, error), stopped error) {
	const maxFailedChecks = 3
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	failedChecks := 0
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			stop, err := check(ctx)
			if ctx.Err() != nil {
				return
			}
			if err != nil {
				problem := gitProblem(err)
				if problem.Code == "STATE_LOCKED" {
					continue
				}
				failedChecks++
				if failedChecks >= maxFailedChecks || problem.Code == "SCHEMA_UNSUPPORTED" {
					cancel(err)
					return
				}
				continue
			}
			failedChecks = 0
			if stop {
				cancel(stopped)
				return
			}
		}
	}
}

func (s *Store) guardSync(root *os.Root) error {
	ops, e := s.syncOperations(root)
	if e != nil {
		return e
	}
	for _, op := range ops {
		if op.State == "running" || op.State == "interrupted" {
			return &OperationError{Fault: &domain.Fault{Code: "STATE_LOCKED", Message: "A catalog transfer is running or interrupted. Inspect, reconcile, or stop it before another mutation."}, OperationID: op.ID}
		}
	}
	return nil
}
func (s *Store) saveSyncOperation(root *os.Root, op SyncOperation) error {
	if e := directory(root, "sync-operations"); e != nil {
		return e
	}
	raw, _ := domain.Encode(op)
	if e := s.checkDocument("sync-operation", raw); e != nil {
		return e
	}
	return atomic(root, "sync-operations/"+op.ID+".json", raw)
}

func (op *SyncOperation) markAccepted() {
	op.State = "succeeded"
	op.Accepted = true
	op.Cancel = false
	op.Error = nil
	now := time.Now().UTC().Format(time.RFC3339Nano)
	op.Finished = &now
}

func (s *Store) syncUpdate(ctx context.Context, id string, update func(*SyncOperation) error) (SyncOperation, error) {
	var out SyncOperation
	e := s.locked(ctx, true, func(root *os.Root) error {
		ops, e := s.syncOperations(root)
		if e != nil {
			return e
		}
		for _, op := range ops {
			if op.ID != id {
				continue
			}
			if e = update(&op); e != nil {
				return e
			}
			out = op
			return s.saveSyncOperation(root, op)
		}
		return domain.Fail("RESOURCE_NOT_FOUND", "This sync operation was not found.")
	})
	return out, e
}
func (s *Store) SyncApply(ctx context.Context, p SyncPlan, request, digest string) (SyncOperation, error) {
	return s.syncApply(ctx, p, request, digest, "")
}

func (s *Store) syncApply(ctx context.Context, p SyncPlan, request, digest, uploadRevision string) (SyncOperation, error) {
	var op SyncOperation
	var lease *flock.Flock
	var cache string
	defer func() {
		if lease != nil {
			_ = lease.Close()
		}
	}()
	created := false
	e := s.locked(ctx, true, func(root *os.Root) error {
		view, e := s.syncView(root, true)
		if e != nil {
			return e
		}
		migration := p.Arguments["migrateCatalog"] == true
		// Explicit device consent authorizes only ordinary background catalog uploads.
		if uploadRevision != "" {
			if p.Command != "sync.upload" || migration || digest != automaticCatalogUploadDigest {
				return domain.Fail("INVALID_ARGUMENT", "Automatic approval is limited to ordinary catalog uploads.")
			}
			if e := checkAutomaticUpload(root, view.Snapshot, uploadRevision); e != nil {
				return e
			}
		}
		if e := requireApprovedJob(ctx, migration || (p.Command == "sync.upload" && view.Snapshot.Catalog.Version == 2 && uploadRevision == "")); e != nil {
			return e
		}
		ops, e := s.syncOperations(root)
		if e != nil {
			return e
		}
		for _, existing := range ops {
			if existing.RequestID == request {
				if existing.Digest != digest {
					return domain.Fail("REQUEST_ID_REUSED", "This execution ID has another body.")
				}
				op = existing
				return nil
			}
			if existing.Plan.ID == p.ID {
				op = existing
				return nil
			}
		}
		if receipt, e := s.receiptByRequest(root, view.Snapshot, request, digest); e != nil {
			return e
		} else if receipt != nil {
			return domain.Fail("INTERRUPTED", "This request already has an acceptance receipt. Inspect its original operation instead of replaying it.")
		}
		if e = s.guardOperations(root); e != nil {
			return e
		}
		if p.State != "ready" {
			return domain.Fail("PLAN_BLOCKED", "Resolve catalog conflicts before accepting this plan.")
		}
		if e = s.validateSyncPlan(p); e != nil {
			return e
		}
		if view.Snapshot.Local.DeviceID != p.DeviceID {
			return domain.Fail("PLAN_DEVICE_MISMATCH", "The sync plan belongs to another device.")
		}
		if view.Initialized != p.Initialized || view.Snapshot.CatalogRevision() != p.Before.CatalogRevision() || view.Snapshot.Local.Revision != p.Before.Local.Revision {
			return domain.Fail("PLAN_STALE", "The catalog or local settings changed after this preview.")
		}
		if len(p.GitLabMappings) > 0 {
			mappings, err := selectedCatalogGitLab(root, p)
			if err != nil {
				return err
			}
			if !slices.Equal(mappings, p.GitLabMappings) {
				return domain.Fail("PLAN_STALE", "The selected GitLab mappings changed after this preview.")
			}
		}
		lease, cache, e = s.syncCacheLocked(root)
		if e != nil {
			return e
		}
		op = SyncOperation{Format: "warigari.sync-operation", Version: 1, ID: domain.ID("op"), Plan: p, RequestID: request, Digest: digest, State: "running", Started: time.Now().UTC().Format(time.RFC3339Nano)}
		if e = s.saveSyncOperation(root, op); e != nil {
			return e
		}
		created = true
		return nil
	})
	// Only the caller that persisted a new journal starts the transfer.
	if e != nil || !created {
		return op, e
	}
	return s.runSync(ctx, cache, op, false)
}
func (s *Store) runSync(ctx context.Context, cache string, op SyncOperation, resume bool) (SyncOperation, error) {
	e := s.locked(ctx, false, func(root *os.Root) error {
		ops, e := s.syncOperations(root)
		if e != nil {
			return e
		}
		for _, current := range ops {
			if current.ID == op.ID {
				op = current
				return nil
			}
		}
		return domain.Fail("RESOURCE_NOT_FOUND", "The original sync operation is unavailable.")
	})
	if e != nil {
		return op, e
	}
	if op.Accepted || (!resume && op.State != "running") {
		return op, nil
	}
	if op.Cancel {
		return op, domain.Fail("PLAN_BLOCKED", "This transfer was explicitly stopped. Review a fresh comparison.")
	}
	work, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	operationID := op.ID
	go watchSyncCancellation(work, cancel, func(ctx context.Context) (bool, error) {
		return s.syncCancellationRequested(ctx, operationID)
	})
	finish := func(err error, uncertain bool) (SyncOperation, error) {
		// Transport reports cancellation without the reason the monitor stopped it.
		var cause *domain.Fault
		if ctx.Err() == nil && errors.As(context.Cause(work), &cause) {
			err = cause
		}
		problem := gitProblem(err)
		saved, e := s.syncUpdate(context.Background(), operationID, func(v *SyncOperation) error {
			v.Error = problem
			v.State = "failed"
			if uncertain {
				v.State = "interrupted"
			}
			if v.Cancel || ctx.Err() != nil {
				v.State = "cancelled"
				if uncertain {
					v.State = "interrupted"
				}
			}
			now := time.Now().UTC().Format(time.RFC3339Nano)
			v.Finished = &now
			return nil
		})
		if e != nil {
			journalProblem := gitProblem(e)
			message := fmt.Sprintf("%s Could not record the failure for catalog transfer %s (%s). %s", problem.Message, operationID, journalProblem.Code, journalProblem.Message)
			log.Printf("Catalog transfer failed [%s]. %s", problem.Code, message)
			return saved, domain.Fail(problem.Code, message)
		}
		return saved, nil
	}
	// A metadata WAL may already have accepted the exact request before its reply was lost.
	accepted := false
	e = s.locked(work, false, func(root *os.Root) error {
		view, e := s.syncView(root, true)
		if e != nil {
			return e
		}
		if r, e := s.findReceipt(root, view.Snapshot, op.Plan.ID); e != nil {
			return e
		} else if r != nil {
			if r.Reverted {
				return domain.Fail("PLAN_BLOCKED", "Metadata recovery superseded this transfer.")
			}
			if view.Snapshot.Local.DeviceID != op.Plan.DeviceID || !syncReceiptMatches(r, op) {
				return domain.Fail("SCHEMA_INVALID", "Local acceptance evidence belongs to a different transfer.")
			}
			accepted = true
		}
		return nil
	})
	if e != nil {
		return finish(e, false)
	}
	if accepted {
		return s.syncUpdate(context.Background(), op.ID, func(v *SyncOperation) error {
			v.markAccepted()
			return nil
		})
	}
	if e = s.syncAccess(work, op.Plan.Configuration, op.Plan.Command == "sync.upload"); e != nil {
		return finish(e, op.Commit != "")
	}
	head, remote, present, e := s.observeCatalog(work, cache, op.Plan.Configuration, "")
	if e != nil {
		return finish(e, op.Commit != "")
	}
	if resume && op.Plan.Command == "sync.upload" && op.Commit == "" {
		return finish(domain.Fail("PLAN_BLOCKED", "No remote commit intent was recorded. Stop this operation and review a fresh upload rather than replaying it."), false)
	}
	if op.Commit != "" {
		if head == "" {
			return finish(domain.Fail("INTERRUPTED", "The recorded commit is not confirmed on the selected branch."), true)
		}
		if _, e = s.gitClient().CatalogGit(work, cache, "merge-base", "--is-ancestor", op.Commit, head); e != nil {
			return finish(domain.Fail("INTERRUPTED", "The recorded commit is not reachable from the current remote branch. No push was replayed."), true)
		}
	} else if head != op.Plan.RemoteHead || present != op.Plan.RemotePresent || domain.Hash(remote) != domain.Hash(op.Plan.Remote) {
		return finish(domain.Fail("PLAN_STALE", "The remote catalog or branch changed. Create a fresh comparison."), false)
	}
	if op.Plan.Command == "sync.upload" && op.Commit == "" {
		if op.Plan.Arguments["migrateCatalog"] == true {
			document, err := s.readCatalogGitLab(work, cache, head)
			if err != nil {
				return finish(err, false)
			}
			if !slices.Equal(document.Entries, op.Plan.LegacyGitLab) {
				return finish(domain.Fail("PLAN_STALE", "The migration no longer matches the shared GitLab entries at the reviewed commit."), false)
			}
		}
		commit, e := s.createSyncCommit(work, cache, head, op)
		if e != nil {
			return finish(e, false)
		}
		commitID := string(commit)
		_, e = s.syncUpdate(work, op.ID, func(v *SyncOperation) error {
			if v.Cancel {
				return domain.Fail("CANCELLED", "The upload was cancelled before the push was recorded.")
			}
			v.Commit = commitID
			return nil
		})
		if e != nil {
			return finish(e, false)
		}
		op.Commit = commitID
		if s.Fault != nil {
			if e = s.Fault("before-sync-push"); e != nil {
				return finish(e, false)
			}
		}
		uncertain, err := s.pushSyncCommit(work, cache, op)
		if err != nil {
			return finish(err, uncertain)
		}
	}
	if op.Plan.Command == "sync.upload" {
		if err := s.recordSyncConfirmation(context.Background(), op); err != nil {
			problem := gitProblem(err)
			log.Printf("Could not record remote confirmation for catalog transfer %s [%s]. %s", operationID, problem.Code, problem.Message)
		}
	}
	if s.Fault != nil {
		if e = s.Fault("before-sync-accept"); e != nil {
			return finish(e, op.Commit != "")
		}
	}
	localIntent, e := s.acceptSyncCatalog(work, op)
	if e != nil {
		return finish(e, localIntent || op.Commit != "")
	}
	return s.syncUpdate(context.Background(), op.ID, func(v *SyncOperation) error {
		v.markAccepted()
		return nil
	})
}

func (s *Store) acceptSyncCatalog(ctx context.Context, op SyncOperation) (bool, error) {
	var intentAttempted bool
	err := s.locked(ctx, true, func(root *os.Root) error {
		view, e := s.syncView(root, true)
		if e != nil {
			return e
		}
		currentOps, e := s.syncOperations(root)
		if e != nil {
			return e
		}
		for _, current := range currentOps {
			if current.ID == op.ID && current.Cancel {
				return domain.Fail("CANCELLED", "Catalog acceptance was stopped; remote effects may already exist.")
			}
		}
		if view.Snapshot.Local.DeviceID != op.Plan.DeviceID || view.Initialized != op.Plan.Initialized || view.Snapshot.CatalogRevision() != op.Plan.Before.CatalogRevision() || view.Snapshot.Local.Revision != op.Plan.Before.Local.Revision {
			return domain.Fail("PLAN_STALE", "Local state changed before catalog acceptance. Existing state was preserved.")
		}
		target := domain.Clone(view.Snapshot)
		if op.Plan.Command == "sync.connect" {
			target.Local.Sync = &op.Plan.Configuration
			target.SyncBase = nil
			if old := op.Plan.Before.Local.Sync; old != nil && old.Repository == op.Plan.Configuration.Repository && old.Branch == op.Plan.Configuration.Branch {
				target.SyncBase = op.Plan.Before.SyncBase
			}
		} else {
			target.Catalog = op.Plan.Target.Canonical()
			baseline := op.Plan.Remote.Canonical()
			revision := op.Plan.RemoteHead
			if op.Plan.Command == "sync.upload" {
				baseline = op.Plan.Target.Canonical()
				revision = op.Commit
			}
			target.SyncBase = &baseline
			config := op.Plan.Configuration
			hash := domain.Hash(baseline)
			config.AcceptedRevision = &hash
			if revision != "" {
				revision = "git:" + revision
				config.RemoteRevision = &revision
			}
			target.Local.Sync = &config
			s.acceptPlacements(&target, view.Snapshot.Catalog)
		}
		target.Refresh()
		receipt := domain.Receipt{PlanID: op.Plan.ID, RequestID: op.RequestID, RequestDigest: op.Digest, Command: op.Plan.Command, CatalogRevision: target.CatalogRevision(), LocalRevision: target.Local.Revision, OperationID: op.ID}
		if e := s.addReceipt(root, &target, receipt); e != nil {
			return e
		}
		intentAttempted, e = s.commitWithIntent(root, view, target)
		return e
	})
	return intentAttempted, err
}

func (s *Store) acceptPlacements(target *domain.Snapshot, before domain.Catalog) {
	previousRemotes := map[string]*domain.ProjectRemote{}
	for _, w := range before.Workspaces {
		for _, r := range w.Repositories {
			previousRemotes[r.ID] = domain.RepositorySourceFor(r).Origin
		}
	}
	workspaces := make(map[string]*domain.Workspace, len(target.Catalog.Workspaces))
	for i := range target.Catalog.Workspaces {
		w := &target.Catalog.Workspaces[i]
		workspaces[w.ID] = w
	}
	revision := target.CatalogRevision()
	for i := range target.Local.Workspaces {
		local := &target.Local.Workspaces[i]
		var paths map[string]string
		var unchangedRepositories map[string]bool
		if w := workspaces[local.WorkspaceID]; w != nil {
			paths = domain.WorkspacePaths(*w)
			unchangedRepositories = make(map[string]bool, len(w.Repositories))
			for _, r := range w.Repositories {
				previous, exists := previousRemotes[r.ID]
				origin := domain.RepositorySourceFor(r).Origin
				sameRemote := previous == origin || (previous != nil && origin != nil && *previous == *origin)
				unchangedRepositories[r.ID] = exists && sameRemote
			}
		}
		local.TargetRevision = &revision
		for j := range local.Bindings {
			b := &local.Bindings[j]
			desired, exists := paths[b.EntityID]
			b.Orphaned = !exists
			identityMatches := b.Kind != "repository" || unchangedRepositories[b.EntityID]
			if exists && identityMatches && b.ActualPath == desired && b.AppliedRevision != nil {
				b.AppliedRevision = &revision
			} else {
				b.AppliedRevision = nil
			}
		}
	}
}
func (s *Store) SyncOperations(ctx context.Context, id, action string) ([]SyncOperation, error) {
	out := []SyncOperation{}
	e := s.locked(ctx, action == "cancel", func(root *os.Root) error {
		ops, e := s.syncOperations(root)
		if e != nil {
			return e
		}
		for _, op := range ops {
			if id != "" && op.ID != id {
				continue
			}
			// Recover committed acceptance before cancelling, including journals
			// marked cancelled before their acceptance receipt was checked.
			if !op.Accepted && (action == "cancel" || (action == "resume" && op.Cancel)) {
				view, err := s.loadBase(root, true)
				if err != nil {
					return err
				}
				receipt, err := s.findReceipt(root, view.Snapshot, op.Plan.ID)
				if err != nil {
					return err
				}
				if view.Snapshot.Local.DeviceID == op.Plan.DeviceID && syncReceiptMatches(receipt, op) {
					op.markAccepted()
					if err = s.saveSyncOperation(root, op); err != nil {
						return err
					}
				}
			}
			if action == "cancel" && !op.Accepted && op.State != "succeeded" {
				op.Cancel = true
				owner := flock.New(filepath.Join(s.Directory, "sync-cache", ".lock"))
				defer owner.Close()
				free, lockErr := owner.TryLock()
				if lockErr != nil {
					return lockErr
				}
				if free {
					op.State = "cancelled"
					now := time.Now().UTC().Format(time.RFC3339Nano)
					op.Finished = &now
				}

				op.Error = gitProblem(domain.Fail("CANCELLED", "Further catalog work was stopped. A remote commit may already exist; local acceptance was not rolled back."))
				if e = s.saveSyncOperation(root, op); e != nil {
					return e
				}
			}
			out = append(out, op)
		}
		return nil
	})
	if e != nil {
		return out, e
	}
	// No match lets the dispatcher check the Git and filesystem journals.
	if action == "resume" && len(out) != 0 {
		if len(out) != 1 {
			return nil, domain.Fail("RESOURCE_NOT_FOUND", "The sync operation was not found.")
		}
		if out[0].Accepted {
			return out, nil
		}
		if out[0].Cancel {
			return out, domain.Fail("PLAN_BLOCKED", "A stopped transfer requires a fresh comparison; it is not replayed.")
		}
		lease, cache, e := s.syncCache(ctx)
		if e != nil {
			return out, e
		}
		defer lease.Close()
		value, e := s.runSync(ctx, cache, out[0], true)
		return []SyncOperation{value}, e
	}
	return out, nil
}
func (s *Store) SyncCancelPlan(ctx context.Context, id string) error {
	return s.locked(ctx, true, func(root *os.Root) error {
		ops, e := s.syncOperations(root)
		if e != nil {
			return e
		}
		for _, op := range ops {
			if op.Plan.ID == id {
				return domain.Fail("PLAN_BLOCKED", "This sync plan already has operation evidence. Stop that operation instead.")
			}
		}
		plans, e := s.syncPlans(root)
		if e != nil {
			return e
		}
		for _, p := range plans {
			if p.ID == id {
				p.State = "cancelled"
				return s.saveSyncPlan(root, p)
			}
		}
		return domain.Fail("RESOURCE_NOT_FOUND", "The sync plan was not found.")
	})
}
func (s *Store) SyncStatus(ctx context.Context) (map[string]any, error) {
	view, e := s.Load(ctx)
	if e != nil {
		return nil, e
	}
	gitlab, e := s.placementGitLabOrigins(view)
	if e != nil {
		return nil, e
	}
	policy, e := s.policy(view)
	if e != nil {
		return nil, e
	}
	pending := []any{}
	unconfigured := []domain.Workspace{}
	locals := make(map[string]*domain.LocalWorkspace, len(view.Snapshot.Local.Workspaces))
	for i := range view.Snapshot.Local.Workspaces {
		local := &view.Snapshot.Local.Workspaces[i]
		locals[local.WorkspaceID] = local
	}
	for _, w := range view.Snapshot.Catalog.Workspaces {
		local := locals[w.ID]
		if local == nil {
			unconfigured = append(unconfigured, w)
			continue
		}
		paths := domain.WorkspacePaths(w)
		bindings := bindingsByID(local)
		omit := policy.omitted(&w, local)
		workspaceRoot, rootErr := os.OpenRoot(local.Root)
		isPending := func(b *domain.Binding, p string) bool {
			return !hasRecordedPlacement(b, p) || !placementIdentityVerified(workspaceRoot, b)
		}
		for _, c := range w.Categories {
			b := bindings[c.ID]
			if omit[c.ID] == "" && isPending(b, paths[c.ID]) {
				pending = append(pending, map[string]any{"workspaceId": w.ID, "entityId": c.ID, "kind": "category", "desiredPath": paths[c.ID], "hasBinding": b != nil})
			}
		}
		for _, r := range w.Repositories {
			b := bindings[r.ID]
			if omit[r.ID] == "" && isPending(b, paths[r.ID]) {
				pending = append(pending, map[string]any{"workspaceId": w.ID, "entityId": r.ID, "kind": "repository", "desiredPath": paths[r.ID], "clonable": r.GitHub != nil || gitlab[r.ID], "hasBinding": b != nil})
			}
		}
		if rootErr == nil {
			_ = workspaceRoot.Close()
		}
	}
	sort.SliceStable(pending, func(i, j int) bool {
		a := pending[i].(map[string]any)["desiredPath"].(string)
		b := pending[j].(map[string]any)["desiredPath"].(string)
		if len(strings.Split(a, "/")) != len(strings.Split(b, "/")) {
			return len(strings.Split(a, "/")) < len(strings.Split(b, "/"))
		}
		return a < b
	})
	orphans := []any{}
	for _, local := range view.Snapshot.Local.Workspaces {
		for _, b := range local.Bindings {
			if b.Orphaned {
				orphans = append(orphans, map[string]any{"workspaceId": local.WorkspaceID, "root": local.Root, "binding": b})
			}
		}
	}
	return map[string]any{"connected": view.Snapshot.Local.Sync != nil, "configuration": view.Snapshot.Local.Sync, "catalogRevision": view.Snapshot.CatalogRevision(), "pendingPlacements": pending, "unconfiguredWorkspaces": unconfigured, "orphanBindings": orphans, "automaticSync": false}, nil
}

// Reconcile reports accepted placement intent; each physical item is separately reviewable.
func (s *Store) Reconcile(ctx context.Context, workspace string) (map[string]any, error) {
	catalog, e := s.Catalog(ctx, workspace)
	if e != nil {
		return nil, e
	}
	return catalog, nil
}
