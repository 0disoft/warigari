package storage

import (
	"context"
	"encoding/json"

	"warigari/internal/domain"
)

const catalogProfilesFile = "restore-profiles.json"

type catalogProfilesDocument struct {
	Format   string                  `json:"format"`
	Version  int                     `json:"schemaVersion"`
	Profiles []domain.RestoreProfile `json:"profiles"`
}

func (s *Store) readCatalogProfiles(ctx context.Context, cache, head string) ([]domain.RestoreProfile, error) {
	raw, present, err := s.readCatalogBlob(ctx, cache, head, catalogProfilesFile,
		"restore-profiles.json must be an ordinary non-executable Git blob.")
	if err != nil || !present {
		return nil, err
	}
	if err := s.checkDocument("restore-profiles", raw); err != nil {
		return nil, err
	}
	var document catalogProfilesDocument
	if err := json.Unmarshal(raw, &document); err != nil {
		return nil, domain.Fail("SCHEMA_INVALID", "The shared restore profiles could not be decoded.")
	}
	return document.Profiles, nil
}

func (s *Store) indexCatalogProfiles(ctx context.Context, cache, head string, op SyncOperation) error {
	profiles := op.Plan.Target.Profiles
	if len(profiles) == 0 && len(op.Plan.Remote.Profiles) == 0 {
		return nil
	}
	if !op.Plan.RemotePresent {
		existing, err := s.readCatalogProfiles(ctx, cache, head)
		if err != nil {
			return err
		}
		if existing != nil {
			return domain.Fail("PATH_CONFLICT", "The branch already contains restore-profiles.json without a version 2 catalog.")
		}
	}
	if profiles == nil {
		profiles = []domain.RestoreProfile{}
	}
	document := catalogProfilesDocument{Format: "warigari.restore-profiles", Version: 1, Profiles: profiles}
	raw, err := domain.Encode(document)
	if err != nil {
		return err
	}
	return s.indexSyncFile(ctx, cache, op.ID, catalogProfilesFile, raw)
}
