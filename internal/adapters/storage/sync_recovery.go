package storage

import (
	"context"
	"errors"
	"os"
	"warigari/internal/domain"
)

type SyncRecovery struct {
	Phase           string             `json:"phase"`
	NextAction      string             `json:"nextAction"`
	InspectionError *domain.Diagnostic `json:"inspectionError,omitempty"`
}

type SyncTransfer struct {
	Operation SyncOperation
	Recovery  SyncRecovery
}

// The confirmation is separate from the v1 journal so older clients can still
// recover the operation. It records a past observation, not the current head.
func syncConfirmation(op SyncOperation) string {
	return domain.Hash([]string{"warigari.sync-confirmation.v1", op.ID, op.Plan.ID, op.Digest, op.Commit})
}

func (s *Store) recordSyncConfirmation(ctx context.Context, op SyncOperation) error {
	return s.locked(ctx, true, func(root *os.Root) error {
		if err := directory(root, "sync-operations"); err != nil {
			return err
		}
		return atomic(root, "sync-operations/"+op.ID+".confirmed", []byte(syncConfirmation(op)))
	})
}

func syncReceiptMatches(receipt *domain.Receipt, op SyncOperation) bool {
	return receipt != nil && !receipt.Reverted && receipt.OperationID == op.ID &&
		receipt.RequestID == op.RequestID && receipt.RequestDigest == op.Digest && receipt.Command == op.Plan.Command
}

// SyncTransfers inspects local evidence only. In particular, an intent is not
// proof of a push, and an unpublished WAL is not proof of local acceptance.
func (s *Store) SyncTransfers(ctx context.Context, id string) ([]SyncTransfer, error) {
	out := []SyncTransfer{}
	err := s.locked(ctx, false, func(root *os.Root) error {
		ops, err := s.syncOperations(root)
		if err != nil {
			return err
		}
		var snapshot domain.Snapshot
		var snapshotErr error
		snapshotRead := false
		for _, op := range ops {
			if id != "" && op.ID != id {
				continue
			}
			recovery := SyncRecovery{Phase: "before-remote", NextAction: "fresh-review"}
			if op.Plan.Command != "sync.upload" {
				recovery.Phase = "awaiting-local-acceptance"
			} else if op.Commit != "" {
				recovery.Phase = "remote-unconfirmed"
				raw, err := read(root, "sync-operations/"+op.ID+".confirmed")
				switch {
				case err == nil && string(raw) == syncConfirmation(op):
					recovery.Phase = "remote-confirmed"
				case err == nil:
					recovery.InspectionError = gitProblem(domain.Fail("SCHEMA_INVALID", "The remote confirmation does not match this operation."))
				case !errors.Is(err, os.ErrNotExist):
					recovery.InspectionError = gitProblem(err)
				}
			}
			accepted := op.Accepted
			if !accepted {
				if !snapshotRead {
					snapshotRead = true
					raw, err := read(root, "state.json")
					if err == nil {
						snapshot, err = s.currentSnapshot(raw, domain.Digest(raw))
					}
					if !errors.Is(err, os.ErrNotExist) {
						snapshotErr = err
					}
				}
				err := snapshotErr
				if err == nil && snapshot.Local.DeviceID == op.Plan.DeviceID {
					var receipt *domain.Receipt
					receipt, err = s.findReceipt(root, snapshot, op.Plan.ID)
					accepted = syncReceiptMatches(receipt, op)
				}
				if err != nil && recovery.InspectionError == nil {
					recovery.InspectionError = gitProblem(err)
				}
			}
			switch {
			case accepted:
				recovery.Phase, recovery.NextAction = "local-accepted", "none"
			case op.Cancel:
				// A stopped operation can never be replayed.
			case op.Commit != "" || (op.Plan.Command != "sync.upload" && (op.State == "running" || op.State == "interrupted")):
				recovery.NextAction = "verify-and-resume"
			case op.State == "running":
				recovery.NextAction = "wait-or-stop"
			}
			out = append(out, SyncTransfer{Operation: op, Recovery: recovery})
		}
		return nil
	})
	return out, err
}
