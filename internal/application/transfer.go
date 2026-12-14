package application

import (
	"context"
	"warigari/internal/adapters/storage"
	"warigari/internal/domain"
)

type TransferOptions struct {
	Action, Workspace, File, Base, Review, HTML string
	IDs                                         []string
	Mismatches, Confirmed                       bool
}

// Transfer is local-only. Package and report paths must not be accepted over HTTP.
func (s *Service) Transfer(ctx context.Context, id string, o TransferOptions) Result {
	if !validRequestID.MatchString(id) || o.File == "" {
		return Failure(id, "INVALID_ARGUMENT", "Supply a valid request ID and a package file.")
	}
	if o.Confirmed != (o.Review != "") {
		return Failure(id, "USER_SELECTION_REQUIRED", "Use --review DIGEST and --yes together after preview.")
	}
	store, err := s.stateStore()
	if err != nil {
		return failResult(id, err)
	}
	if o.Action == "export" {
		p, e := store.ExportOffline(ctx, o.Workspace, o.IDs, o.File, o.Base, o.Review, s.environmentTools())
		if e != nil {
			return failResult(id, e)
		}
		return Success(id, p)
	}
	var data any
	incomplete := false
	err = store.OpenOffline(ctx, o.File, o.Base, func(ctx context.Context, p storage.OfflinePackage) error {
		var e error
		switch o.Action {
		case "inspect":
			data = p
		case "import":
			data, e = store.ImportOffline(ctx, p, o.Review)
		case "compare":
			data, e = store.CompareOffline(ctx, p, s.environmentTools(), o.Mismatches, o.HTML)
		case "restore", "resume":
			r, err := store.RestoreOffline(ctx, p, o.Review, s.applyOfflinePlan)
			data = r
			e = err
			for _, row := range r.Projects {
				if o.Confirmed && row.Action != "restored" && row.Action != "reuse" {
					incomplete = true
				}
			}
		default:
			return domain.Fail("INVALID_ARGUMENT", "Select a transfer action.")
		}
		return e
	})
	if err != nil {
		return failResult(id, err)
	}
	if incomplete {
		r := Failure(id, "PARTIAL_FAILURE", "Inspect the preserved or failed projects before resuming.")
		r.Data = data
		return r
	}
	return Success(id, data)
}
func (s *Service) applyOfflinePlan(ctx context.Context, ws, plan string) (string, error) {
	id := ID("req")
	intent := &JobIntent{Command: "plan.apply", WorkspaceID: ws, Arguments: map[string]any{"planId": plan}}
	r := s.DispatchJob(ctx, JobRequest{APIVersion: 2, RequestID: id, Action: "submit", Intent: intent})
	if r.OK {
		r = s.DispatchJob(ctx, JobRequest{APIVersion: 2, RequestID: id, Action: "run", JobID: id})
	}
	if !r.OK {
		if len(r.Errors) > 0 {
			return id, domain.Fail(r.Errors[0].Code, r.Errors[0].Message)
		}
		return id, domain.Fail("GIT_FAILED", "Inspect the offline clone job.")
	}
	return id, nil
}
