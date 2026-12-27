package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"

	"warigari/internal/domain"
)

const autoUploadFile = "catalog-auto-upload.json"

var automaticCatalogUploadDigest = domain.Hash("automatic catalog upload")

type autoUploadPreference struct {
	Version    int    `json:"schemaVersion"`
	Connection string `json:"connection"`
	Consent    string `json:"consent"`
}

type CatalogAutoUpload struct {
	Connection string `json:"connection"`
	Enabled    bool   `json:"enabled"`
	HasBase    bool   `json:"hasBaseline"`
	Revision   string `json:"-"`
}

func readAutoUploadPreference(root *os.Root) (autoUploadPreference, error) {
	var preference autoUploadPreference
	if root == nil {
		return preference, nil
	}
	raw, err := read(root, autoUploadFile)
	if errors.Is(err, os.ErrNotExist) {
		return preference, nil
	}
	if err != nil {
		return preference, err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if _, err := domain.Parse(raw); err != nil || decoder.Decode(&preference) != nil || preference.Version != 1 ||
		preference.Connection == "" || (preference.Consent != "" && !domain.ValidRequestID(preference.Consent)) {
		return autoUploadPreference{}, domain.Fail("SCHEMA_INVALID", "The saved automatic catalog upload setting could not be read.")
	}
	return preference, nil
}

// CatalogConnection identifies the destination without retaining credentials or mutable revisions.
func CatalogConnection(target domain.Sync) string {
	if target.Branch == "" {
		return ""
	}
	target.AcceptedRevision, target.RemoteRevision = nil, nil
	return domain.Hash(target)
}

func catalogAutoUpload(snapshot domain.Snapshot, preference autoUploadPreference) CatalogAutoUpload {
	connection := snapshot.Local.Sync
	if connection == nil {
		return CatalogAutoUpload{}
	}
	// An accepted remote commit changes during ordinary synchronization; the destination does not.
	status := CatalogAutoUpload{Connection: CatalogConnection(*connection), HasBase: snapshot.SyncBase != nil && connection.AcceptedRevision != nil}
	status.Enabled = preference.Connection == status.Connection && preference.Consent != ""
	if status.Enabled && status.HasBase {
		if catalog := snapshot.CatalogRevision(); catalog != *connection.AcceptedRevision {
			status.Revision = domain.Hash([]string{preference.Consent, catalog, *connection.AcceptedRevision})
		}
	}
	return status
}

func (s *Store) CatalogAutoUpload(ctx context.Context) (CatalogAutoUpload, error) {
	var status CatalogAutoUpload
	err := s.locked(ctx, false, func(root *os.Root) error {
		preference, err := readAutoUploadPreference(root)
		if err != nil {
			return err
		}
		view, err := s.loadBase(root, false)
		if err != nil {
			return err
		}
		status = catalogAutoUpload(view.Snapshot, preference)
		return nil
	})
	return status, err
}

func (s *Store) SetCatalogAutoUpload(ctx context.Context, expected string, enabled bool) (CatalogAutoUpload, error) {
	var status CatalogAutoUpload
	err := s.locked(ctx, true, func(root *os.Root) error {
		preference, err := readAutoUploadPreference(root)
		if err != nil {
			return err
		}
		view, err := s.loadBase(root, false)
		if err != nil {
			return err
		}
		status = catalogAutoUpload(view.Snapshot, preference)
		if expected == "" || expected != status.Connection {
			return domain.Fail("PLAN_STALE", "The catalog connection changed. Refresh it before changing automatic upload.")
		}
		if enabled == status.Enabled {
			return nil
		}
		preference = autoUploadPreference{Version: 1, Connection: expected}
		if enabled {
			preference.Consent = domain.ID("req")
		}
		data, err := domain.Encode(preference)
		if err != nil {
			return err
		}
		if err := atomic(root, autoUploadFile, data); err != nil {
			return err
		}
		status = catalogAutoUpload(view.Snapshot, preference)
		return nil
	})
	return status, err
}

func checkAutomaticUpload(root *os.Root, snapshot domain.Snapshot, revision string) error {
	preference, err := readAutoUploadPreference(root)
	if err != nil {
		return err
	}
	if revision == "" || catalogAutoUpload(snapshot, preference).Revision != revision {
		return domain.Fail("PLAN_STALE", "The catalog, baseline, or automatic upload consent changed before uploading.")
	}
	return nil
}

// AutoUpload uses the journaled non-force upload and admits only the revision
// for which the background worker observed a quiet period and current consent.
func (s *Store) AutoUpload(ctx context.Context, revision string) (AutomaticCatalogCheck, error) {
	change := Change{Command: "sync.upload", RequestID: domain.ID("req"), RequestDigest: automaticCatalogUploadDigest, Arguments: map[string]any{}}
	plan, err := s.prepareSync(ctx, change, syncPreparation{automatic: true, uploadRevision: revision})
	outcome := AutomaticCatalogCheck{State: "failed", Commit: plan.RemoteHead}
	if err != nil {
		return outcome, err
	}
	if plan.State == "blocked" {
		outcome.State = "conflict"
		return outcome, nil
	}
	if domain.Hash(plan.Target.Canonical()) == domain.Hash(plan.Remote.Canonical()) {
		outcome.State = "current"
		return outcome, nil
	}
	op, err := s.syncApply(ctx, plan, change.RequestID, change.RequestDigest, revision)
	outcome.OperationID = op.ID
	if err != nil {
		return outcome, err
	}
	if op.Error != nil {
		return outcome, domain.Fail(op.Error.Code, op.Error.Message)
	}
	if !op.Accepted || op.State != "succeeded" {
		return outcome, domain.Fail("INTERRUPTED", "The automatic catalog upload was not accepted.")
	}
	return AutomaticCatalogCheck{State: "uploaded", Commit: op.Commit}, nil
}
