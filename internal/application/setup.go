package application

import (
	"context"
	"encoding/json"
	"strings"
	"warigari/internal/adapters/gitclient"
	"warigari/internal/adapters/storage"
)

func (s *Service) dispatchSetup(ctx context.Context, r Request, store *storage.Store) Result {
	id := r.RequestID
	if r.Command == "setup.progress" {
		setup, _ := r.Arguments["setupId"].(string)
		state, err := store.SetupProgress(ctx, setup)
		if err != nil {
			return failResult(id, err)
		}
		return Success(id, state)
	}
	if r.Command == "setup.inspect" {
		records, err := store.SetupHistory(ctx)
		if err != nil {
			return failResult(id, err)
		}
		view, err := store.Load(ctx)
		if err != nil {
			return failResult(id, err)
		}
		cfg := view.Snapshot.Local.Sync
		tools := s.localToolAvailability()
		authenticated := false
		if tools["gh"] == "available" {
			data, err := store.GitHub(ctx, "auth.status", nil, false, id, "")
			if accounts, ok := data.(gitclient.Accounts); err == nil && ok {
				for _, a := range accounts.Accounts {
					if a.State == "authenticated" && ((accounts.Selected != nil && *accounts.Selected == a.Login) || (accounts.Selected == nil && a.Active)) {
						authenticated = true
					}
				}
			}
		}
		return Success(id, map[string]any{"git": tools["git"] == "available", "github": authenticated, "catalog": cfg != nil && cfg.AcceptedRevision != nil, "setups": records})
	}
	if include, _ := r.Arguments["includePlacements"].(bool); include {
		ctx = storage.WithSetupPlacements(ctx)
	}
	var report storage.SetupReport
	var err error
	if r.Command == "setup.plan" {
		var in storage.SetupInput
		data, _ := json.Marshal(r.Arguments)
		if json.Unmarshal(data, &in) != nil {
			return Failure(id, "INVALID_ARGUMENT", "Invalid setup selection.")
		}
		in.Workspace = r.WorkspaceID
		report, err = store.PlanSetup(ctx, in, s.environmentTools())
	} else {
		setup, _ := r.Arguments["setupId"].(string)
		review, _ := r.Arguments["review"].(string)
		if r.Command == "setup.apply" {
			setup, _, _ = strings.Cut(review, ":")
		}
		report, err = store.ContinueSetup(ctx, setup, strings.TrimPrefix(r.Command, "setup."), review, s.environmentTools())
	}
	if err != nil {
		return failResult(id, err)
	}
	if include, _ := r.Arguments["includePlacements"].(bool); !include {
		for i := range report.Batches {
			report.Batches[i].Revision = ""
		}
	}
	return Success(id, report)
}
