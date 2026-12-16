package storage

import (
	"context"
	"os"
	"warigari/internal/domain"
)

// BackupMetadata extracts portable labels only. Reuse the normal repo.edit
// plan to validate the live binding and protect against stale application.
func (s *Store) BackupMetadata(ctx context.Context, backup, workspace, repo string) (map[string]any, error) {
	if !snapshotFile.MatchString(backup) || workspace == "" || repo == "" {
		return nil, domain.Fail("INVALID_ARGUMENT", "Provide a listed backup, exact workspace ID and repository ID.")
	}
	var out map[string]any
	err := s.locked(ctx, false, func(root *os.Root) error {
		if root == nil {
			return domain.Fail("RESOURCE_NOT_FOUND", "No local backups.")
		}
		raw, err := read(root, "backups/"+backup)
		if err != nil {
			return err
		}
		if snapshotName(domain.Digest(raw)) != "backups/"+backup {
			return domain.Fail("SCHEMA_INVALID", "The backup changed.")
		}
		snapshot, err := s.snapshot(raw)
		if err != nil {
			return err
		}
		w, _ := snapshot.Find(workspace)
		if w != nil {
			for _, entry := range w.Repositories {
				if entry.ID == repo {
					out = map[string]any{"repositoryId": repo, "tags": append([]string{}, entry.Tags...), "description": entry.Description}
					return nil
				}
			}
		}
		return domain.Fail("RESOURCE_NOT_FOUND", "Repository not present in that workspace backup.")
	})
	return out, err
}
