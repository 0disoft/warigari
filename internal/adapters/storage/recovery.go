package storage

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"slices"
	"warigari/internal/adapters/fileops"
	"warigari/internal/domain"
)

func (s *Store) Status(ctx context.Context) (map[string]any, error) {
	result := map[string]any{"initialized": false, "currentDigest": nil, "issue": nil, "directory": s.Directory}
	err := s.locked(ctx, false, func(root *os.Root) error {
		if root == nil {
			return nil
		}
		if data, err := read(root, "state.json"); err == nil {
			result["currentDigest"] = domain.Digest(data)
		} else if !errors.Is(err, os.ErrNotExist) {
			return domain.Fail("IO_FAILED", "Current metadata cannot be safely read.")
		}
		view, err := s.load(root, true)
		if err != nil {
			var fault *domain.Fault
			code := "IO_FAILED"
			if errors.As(err, &fault) {
				code = fault.Code
			}
			result["issue"] = map[string]any{"code": code, "message": err.Error()}
			return nil
		}
		result["initialized"] = view.Initialized
		result["currentDigest"] = view.Digest
		return nil
	})
	return result, err
}

func (s *Store) finishRecovery(root *os.Root) error {
	data, err := read(root, "recovery.json")
	if err != nil {
		return err
	}
	if err = s.checkDocument("recovery-intent", data); err != nil {
		return err
	}
	var pending Pending
	if json.Unmarshal(data, &pending) != nil {
		return domain.Fail("SCHEMA_INVALID", "Invalid recovery intent.")
	}
	current, currentErr := read(root, "state.json")
	exists := currentErr == nil
	if currentErr != nil && !errors.Is(currentErr, os.ErrNotExist) {
		return currentErr
	}
	baseMatches := (!exists && pending.Base == nil) || (exists && pending.Base != nil && domain.Digest(current) == *pending.Base)
	targetMatches := exists && domain.Digest(current) == pending.Target
	if !baseMatches && !targetMatches {
		return domain.Fail("PLAN_STALE", "State changed after recovery was approved.")
	}
	target, err := read(root, snapshotName(pending.Target))
	if err != nil || domain.Digest(target) != pending.Target {
		return domain.Fail("IO_FAILED", "The approved recovery snapshot is unavailable.")
	}
	snapshot, err := s.snapshot(target)
	if err != nil {
		return err
	}
	if err := s.checkReceiptIndex(root, snapshot); err != nil {
		return err
	}
	if !targetMatches {
		if err = atomic(root, "state.json", target); err != nil {
			return err
		}
	}
	if err = atomic(root, "initialized", []byte("warigari.snapshot.v1\n")); err != nil {
		return err
	}
	for _, name := range []string{"pending.json", "recovery.json"} {
		if err = root.Remove(name); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	return syncDirectory(root, ".")
}

// Recovery is a byte-digest preview/confirm path because ordinary plans require
// readable base state. It never touches a workspace directory.
func (s *Store) Restore(ctx context.Context, backupID string, expected *string, confirm bool) (map[string]any, error) {
	result := map[string]any{}
	if !snapshotFile.MatchString(backupID) {
		return nil, domain.Fail("INVALID_ARGUMENT", "Choose a listed recovery snapshot ID.")
	}
	err := s.locked(ctx, confirm, func(root *os.Root) error {
		if root == nil {
			return domain.Fail("RESOURCE_NOT_FOUND", "No recovery snapshots are available.")
		}
		if err := s.guardOperations(root); err != nil {
			return err
		}
		// Explicit recovery can preserve malformed evidence, but cannot downgrade
		// metadata owned by a newer version or discard unknown fields.
		for _, pair := range []struct{ file, schema string }{{"device.json", "device"}, {"pending.json", "pending-write"}, {"recovery.json", "recovery-intent"}} {
			raw, err := read(root, pair.file)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return err
			}
			var fault *domain.Fault
			err = s.checkDocument(pair.schema, raw)
			if errors.As(err, &fault) && (fault.Code == "SCHEMA_UNSUPPORTED" || fault.Code == "UNKNOWN_FIELD") {
				return err
			}
			if err != nil && pair.schema == "device" {
				return domain.Fail("IO_FAILED", "The device seed needs manual inspection before metadata recovery. Its existing bytes were preserved.")
			}
		}
		if _, err := s.plans(root); err != nil {
			var fault *domain.Fault
			if errors.As(err, &fault) && (fault.Code == "SCHEMA_UNSUPPORTED" || fault.Code == "UNKNOWN_FIELD") {
				return err
			}
		}
		selected, err := read(root, "backups/"+backupID)
		if err != nil {
			return domain.Fail("RESOURCE_NOT_FOUND", "The selected recovery snapshot is unavailable.")
		}
		if snapshotName(domain.Digest(selected)) != "backups/"+backupID {
			return domain.Fail("SCHEMA_INVALID", "The selected immutable snapshot was changed.")
		}
		target, err := s.snapshot(selected)
		if err != nil {
			return err
		}
		if err := s.checkReceiptIndex(root, target); err != nil {
			return err
		}
		ops, err := s.operations(root)
		if err != nil {
			return err
		}
		for _, local := range target.Local.Workspaces {
			history := false
			for _, op := range ops {
				if op.Operation.WorkspaceID == local.WorkspaceID {
					for _, step := range op.Steps {
						if step.Done {
							history = true
						}
					}
				}
			}
			if !history {
				continue
			}
			workspace, err := os.OpenRoot(local.Root)
			if err != nil {
				return domain.Fail("PRECONDITION_FAILED", "A backup root with recorded file history is unavailable.")
			}
			for _, b := range local.Bindings {
				actual, e := fileops.ID(workspace, b.ActualPath)
				if e != nil || b.DirectoryIdentity == nil || *b.DirectoryIdentity != domain.Digest([]byte(actual)) {
					workspace.Close()
					return domain.Fail("PRECONDITION_FAILED", "This metadata backup does not match actual folder identities. Use file-operation recovery instead.")
				}
			}
			workspace.Close()
		}
		current, currentErr := read(root, "state.json")
		exists := currentErr == nil
		if currentErr != nil && !errors.Is(currentErr, os.ErrNotExist) {
			return domain.Fail("IO_FAILED", "The current file cannot be preserved safely.")
		}
		var observed *string
		var currentSnapshot domain.Snapshot
		if exists {
			hash := domain.Digest(current)
			observed = &hash
			snapshot, currentValidation := s.snapshot(current)
			var fault *domain.Fault
			if errors.As(currentValidation, &fault) && (fault.Code == "SCHEMA_UNSUPPORTED" || fault.Code == "UNKNOWN_FIELD") {
				return currentValidation
			}
			if currentValidation == nil {
				currentSnapshot = snapshot
			}
		}
		result = map[string]any{"backupId": backupID, "currentDigest": observed, "workspaceCount": len(target.Catalog.Workspaces), "requiresConfirmation": true, "restored": false}
		if !confirm {
			return nil
		}
		if (expected == nil) != (observed == nil) || (expected != nil && *expected != *observed) {
			return domain.Fail("PLAN_STALE", "The current file changed after the recovery preview.")
		}
		// Preserve every known historical request as reverted, so explicit rollback
		// cannot cause an old execution request to run for a second time.
		known := make(map[string]domain.Receipt)
		seen := make(map[string]bool)
		if err := s.visitReceiptEntries(root, target, seen, func(key string, r domain.Receipt) {
			known[key] = r
		}); err != nil {
			return err
		}
		rememberReverted := func(snapshot domain.Snapshot) error {
			return s.visitReceiptEntries(root, snapshot, seen, func(key string, r domain.Receipt) {
				if _, exists := known[key]; key == r.RequestID && !exists {
					r.Reverted = true
					known[key] = r
				}
			})
		}
		if err := rememberReverted(currentSnapshot); err != nil {
			return err
		}
		entries, err := list(root, "backups")
		if err != nil {
			return err
		}
		for _, entry := range entries {
			if !snapshotFile.MatchString(entry.Name()) {
				continue
			}
			raw, err := read(root, "backups/"+entry.Name())
			if err != nil || snapshotName(domain.Digest(raw)) != "backups/"+entry.Name() {
				continue
			}
			old, err := s.snapshot(raw)
			if err != nil {
				continue
			}
			if err := rememberReverted(old); err != nil {
				return err
			}
		}
		for _, key := range slices.Sorted(maps.Keys(known)) {
			r := known[key]
			if key == r.RequestID {
				rememberReceipt(known, r)
			}
		}
		if err := s.saveReceiptEntries(root, &target, known); err != nil {
			return err
		}
		target.Refresh()
		if err = directory(root, "preserved"); err != nil {
			return err
		}
		if exists {
			if err = atomic(root, "preserved/current-"+domain.ID("op")+".json", current); err != nil {
				return err
			}
		}
		for _, name := range []string{"pending.json", "recovery.json"} {
			raw, err := read(root, name)
			if err == nil {
				if err = atomic(root, "preserved/"+name+"-"+domain.ID("op"), raw); err != nil {
					return err
				}
			} else if !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		if _, err = root.Lstat("plans"); err == nil {
			if err = root.Rename("plans", "preserved/plans-"+domain.ID("op")); err != nil {
				return err
			}
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		encoded, _ := domain.Encode(target)
		if err = s.backup(root, encoded); err != nil {
			return err
		}
		intent, _ := domain.Encode(Pending{"warigari.recovery-intent", 1, observed, domain.Digest(encoded)})
		if err = atomic(root, "recovery.json", intent); err != nil {
			return err
		}
		if s.Fault != nil {
			if err = s.Fault("recovery-intent"); err != nil {
				return err
			}
		}
		if err = s.finishRecovery(root); err != nil {
			return err
		}
		result["restored"] = true
		result["requiresConfirmation"] = false
		result["preservedDirectory"] = "preserved"
		return nil
	})
	return result, err
}
