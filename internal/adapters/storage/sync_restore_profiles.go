package storage

import (
	"context"
	"encoding/json"
	"strings"

	"warigari/internal/domain"
)

const catalogProfilesFile = "restore-profiles.json"

type catalogProfilesDocument struct {
	Format   string                  `json:"format"`
	Version  int                     `json:"schemaVersion"`
	Profiles []domain.RestoreProfile `json:"profiles"`
}

func (s *Store) readCatalogProfiles(ctx context.Context, cache, head string) ([]domain.RestoreProfile, error) {
	if head == "" {
		return nil, nil
	}
	entry, err := s.gitClient().CatalogGit(ctx, cache, "ls-tree", head, "--", catalogProfilesFile)
	if err != nil || len(entry) == 0 {
		return nil, err
	}
	fields := strings.Fields(string(entry))
	if len(fields) != 4 || fields[0] != "100644" || fields[1] != "blob" || fields[3] != catalogProfilesFile || !objectID.MatchString(fields[2]) {
		return nil, domain.Fail("SCHEMA_INVALID", "restore-profiles.json must be an ordinary non-executable Git blob.")
	}
	raw, err := s.gitClient().CatalogGit(ctx, cache, "cat-file", "blob", fields[2])
	if err != nil {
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
