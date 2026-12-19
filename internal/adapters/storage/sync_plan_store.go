package storage

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"warigari/internal/domain"
)

func (s *Store) validateSyncPlan(p SyncPlan) error {
	if p.DeviceID != p.Before.Local.DeviceID || p.ID == "" {
		return domain.Fail("SCHEMA_INVALID", "Sync plan device associations do not match.")
	}
	if _, e := s.snapshotBytes(p.Before); e != nil {
		return e
	}
	if e := s.Validator.CheckTyped("request", map[string]any{"apiVersion": 1, "requestId": p.RequestID, "command": p.Command, "mode": "plan", "arguments": p.Arguments}, nil); e != nil {
		return e
	}
	if e := validateCatalogGitLabPlan(p); e != nil {
		return e
	}
	if len(p.LegacyGitLab) > 0 && (p.Command != "sync.upload" || p.Arguments["migrateCatalog"] != true || !validCatalogGitLabEntries(p.LegacyGitLab)) {
		return domain.Fail("SCHEMA_INVALID", "Legacy shared mappings are only valid on a catalog migration upload.")
	}
	if p.Command == "sync.connect" {
		expected := syncConnection(p.Arguments, p.Before.Local.Sync, p.Configuration.Account)
		if domain.Hash(expected) != domain.Hash(p.Configuration) || p.Configuration.Repository != expected.Repository || p.Configuration.Branch != expected.Branch || p.Configuration.Transport != expected.Transport || p.Configuration.Account == "" || domain.Hash(p.Target) != domain.Hash(p.Before.Catalog.Canonical()) || len(p.Conflicts) != 0 {
			return domain.Fail("SCHEMA_INVALID", "The connection plan does not match its typed intent.")
		}
		return nil
	}
	if p.Command != "sync.upload" && p.Command != "sync.download" {
		return domain.Fail("SCHEMA_INVALID", "Unsupported catalog transfer command.")
	}
	if p.Before.Local.Sync == nil || domain.Hash(*p.Before.Local.Sync) != domain.Hash(p.Configuration) {
		return domain.Fail("SCHEMA_INVALID", "The transfer configuration differs from its captured local state.")
	}
	target, conflicts, e := p.compareCatalog(s.Validator)
	if e != nil {
		return e
	}
	if domain.Hash(target) != domain.Hash(p.Target) || domain.Hash(conflicts) != domain.Hash(p.Conflicts) {
		return domain.Fail("SCHEMA_INVALID", "The sync draft or conflict decisions differ from the baseline comparison.")
	}
	if (p.State == "blocked") != (len(p.Conflicts) > 0) && p.State != "cancelled" {
		return domain.Fail("SCHEMA_INVALID", "The conflict state does not match the plan.")
	}
	return nil
}
func (s *Store) syncPlans(root *os.Root) ([]SyncPlan, error) {
	out := []SyncPlan{}
	if root == nil {
		return out, nil
	}
	entries, e := list(root, "sync-plans")
	if errors.Is(e, os.ErrNotExist) {
		return out, nil
	}
	if e != nil {
		return nil, e
	}
	for _, entry := range entries {
		if !planFile.MatchString(entry.Name()) {
			continue
		}
		raw, e := read(root, "sync-plans/"+entry.Name())
		if e != nil {
			return nil, e
		}
		if e = s.checkDocument("sync-plan", raw); e != nil {
			return nil, e
		}
		var p SyncPlan
		_ = json.Unmarshal(raw, &p)
		if p.ID+".json" != entry.Name() {
			return nil, domain.Fail("SCHEMA_INVALID", "A sync plan filename does not match its identity.")
		}
		if e = s.validateSyncPlan(p); e != nil {
			return nil, e
		}
		out = append(out, p)
	}
	return out, nil
}
func (s *Store) saveSyncPlan(root *os.Root, p SyncPlan) error {
	raw, _ := domain.Encode(p)
	if e := s.checkDocument("sync-plan", raw); e != nil {
		return e
	}
	if e := directory(root, "sync-plans"); e != nil {
		return e
	}
	return atomic(root, "sync-plans/"+p.ID+".json", raw)
}

func (s *Store) SyncPlans(ctx context.Context) ([]SyncPlan, error) {
	var out []SyncPlan
	e := s.locked(ctx, false, func(root *os.Root) error { var e error; out, e = s.syncPlans(root); return e })
	return out, e
}
func (s *Store) SyncPlan(ctx context.Context, id string) (*SyncPlan, error) {
	plans, e := s.SyncPlans(ctx)
	if e != nil {
		return nil, e
	}
	for _, p := range plans {
		if p.ID == id {
			return &p, nil
		}
	}
	return nil, nil
}
