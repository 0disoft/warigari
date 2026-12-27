package storage

import (
	"context"
	"warigari/internal/domain"
)

type AutomaticCatalogCheck struct {
	Connection  string
	State       string
	Commit      string
	OperationID string
}

// AutoDownload accepts catalog metadata through the same guarded transfer as a manual download.
func (s *Store) AutoDownload(ctx context.Context) (AutomaticCatalogCheck, error) {
	change := Change{
		Command:       "sync.download",
		RequestID:     domain.ID("req"),
		RequestDigest: automaticCatalogDownloadDigest,
		Arguments:     map[string]any{},
	}
	plan, err := s.prepareSync(ctx, change, syncPreparation{automatic: true})
	outcome := AutomaticCatalogCheck{State: "failed", Commit: plan.RemoteHead, Connection: CatalogConnection(plan.Configuration)}
	if err != nil {
		return outcome, err
	}
	if plan.ID == "" {
		switch {
		case plan.Configuration.Branch == "":
			outcome.State = "unconfigured"
		case !plan.RemotePresent:
			outcome.State = "no-catalog"
		default:
			outcome.State = "current"
		}
		return outcome, nil
	}
	if plan.State == "blocked" {
		outcome.State = "conflict"
		return outcome, nil
	}

	op, err := s.SyncApply(ctx, plan, change.RequestID, change.RequestDigest)
	outcome.OperationID = op.ID
	if err != nil {
		return outcome, err
	}
	if op.Error != nil {
		return outcome, domain.Fail(op.Error.Code, op.Error.Message)
	}
	if !op.Accepted || op.State != "succeeded" {
		return outcome, domain.Fail("INTERRUPTED", "The automatic catalog download was not accepted.")
	}
	outcome.State = "applied"
	return outcome, nil
}
