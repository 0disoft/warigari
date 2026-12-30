package storage

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"

	"warigari/internal/domain"
)

// Branch labels are descriptive. Only the reviewed profile pins authorize a restore.
type WorkSession struct {
	ProfileID string            `json:"profileId"`
	Revision  string            `json:"revision"`
	Name      string            `json:"name"`
	CreatedAt string            `json:"createdAt"`
	Branches  map[string]string `json:"branches"`
}
type SessionEdit struct {
	RestoreProfileEdit
	Branches map[string]string `json:"branches"`
}

func (s *Store) SaveSession(ctx context.Context, workspace, name, id, expected, transport string, ids []string) (SessionEdit, error) {
	return s.SaveSessionBatch(ctx, workspace, name, id, expected, transport, ids, "")
}

func (s *Store) SaveSessionBatch(ctx context.Context, workspace, name, id, expected, transport string, ids []string, batchID string) (SessionEdit, error) {
	var result SessionEdit
	handoff, err := s.CheckHandoff(ctx, workspace, ids, transport)
	if err != nil {
		return result, err
	}
	if len(handoff.Projects) > gitPlanTargetLimit {
		return result, domain.Fail("INVALID_ARGUMENT", "Save up to 128 projects per session and combine sessions in setup.")
	}
	if len(handoff.Projects) == 0 {
		return result, domain.Fail("INVALID_ARGUMENT", "Select linked repositories to save.")
	}
	session := WorkSession{Name: strings.TrimSpace(name), Branches: map[string]string{}}
	for _, row := range handoff.Projects {
		if !eligibleSession(row) {
			return result, domain.Fail("PLAN_BLOCKED", "Review local changes, upstream and remote access with workspace handoff-check before saving.")
		}
		session.Branches[row.RepositoryID] = row.Branch
	}
	if len(handoff.pins) != len(handoff.Projects) {
		return result, domain.Fail("PLAN_BLOCKED", "Some selected projects have no verified commit. Check handoff again.")
	}
	if handoff.pins[0].SourceID == "" {
		return result, domain.Fail("SCHEMA_UNSUPPORTED", "Migrate to catalog v2 before sharing a session.")
	}
	if batchID != "" {
		groups := sessionGroups(handoff)
		if len(groups) != 1 || groups[0].ID != batchID || len(groups[0].IDs) != len(handoff.Projects) {
			return result, domain.Fail("PLAN_STALE", "The checked commits or branches changed. Check this group again.")
		}
	}
	result.Branches = session.Branches
	result.RestoreProfileEdit, err = s.editRestoreProfile(ctx, id, session.Name, "", expected, handoff.pins, false, &session)
	return result, err
}

func sessionFile(id, revision string) string {
	return "session-" + strings.TrimPrefix(domain.Hash([]string{id, revision}), "sha256:") + ".json"
}

func (s *Store) writeWorkSession(root *os.Root, session WorkSession) error {
	session.CreatedAt = time.Now().UTC().Format(time.RFC3339Nano)
	if err := s.Validator.CheckTyped("work-session", session, nil); err != nil {
		return err
	}
	if err := directory(root, "sessions"); err != nil {
		return err
	}
	raw, err := domain.Encode(session)
	if err != nil {
		return err
	}
	return atomic(root, "sessions/"+sessionFile(session.ProfileID, session.Revision), raw)
}

func (s *Store) decodeSession(raw []byte, p domain.RestoreProfile) (WorkSession, error) {
	var session WorkSession
	if err := s.checkDocument("work-session", raw); err != nil {
		return session, err
	}
	current := p.Current()
	if json.Unmarshal(raw, &session) != nil || session.ProfileID != p.ID || session.Name != current.Name || session.Revision != current.Revision || len(session.Branches) != len(current.Entries) {
		return session, domain.Fail("SCHEMA_INVALID", "The session metadata does not match the profile revision.")
	}
	for _, entry := range current.Entries {
		if session.Branches[entry.PlacementID] == "" {
			return session, domain.Fail("SCHEMA_INVALID", "Missing session branch for a placement.")
		}
	}
	return session, nil
}

// A v1.10 client preserves these optional files when rewriting restore-profiles.json.
func (s *Store) remoteSessionFiles(ctx context.Context, cache, head string) (map[string]string, error) {
	files := map[string]string{}
	if head == "" {
		return files, nil
	}
	raw, err := s.gitClient().CatalogGit(ctx, cache, "ls-tree", head)
	if err != nil {
		return nil, err
	}
	for line := range strings.SplitSeq(string(raw), "\n") {
		fields, name, ok := strings.Cut(line, "\t")
		if !ok || !strings.HasPrefix(name, "session-") {
			continue
		}
		parts := strings.Fields(fields)
		if len(parts) != 3 || parts[0] != "100644" || parts[1] != "blob" || !objectID.MatchString(parts[2]) {
			files[name] = ""
		} else {
			files[name] = parts[2]
		}
	}
	return files, nil
}

func (s *Store) Sessions(ctx context.Context) ([]WorkSession, error) {
	view, err := s.Load(ctx)
	if err != nil {
		return []WorkSession{}, err
	}
	return s.sessionsForProfiles(ctx, view, view.Snapshot.Catalog.Profiles)
}

func (s *Store) sessionsForProfiles(ctx context.Context, view View, profiles []domain.RestoreProfile) ([]WorkSession, error) {
	sessions := []WorkSession{}
	if len(profiles) == 0 {
		return sessions, nil
	}
	root, err := os.OpenRoot(s.Directory)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	cache := filepath.Join(s.Directory, "sync-cache", "objects.git")
	var files map[string]string
	for _, p := range profiles {
		name := sessionFile(p.ID, p.Current().Revision)
		raw, err := read(root, "sessions/"+name)
		if errors.Is(err, os.ErrNotExist) {
			sync := view.Snapshot.Local.Sync
			if sync == nil || sync.RemoteRevision == nil {
				continue
			}
			if files == nil {
				files, err = s.remoteSessionFiles(ctx, cache, strings.TrimPrefix(*sync.RemoteRevision, "git:"))
				if err != nil {
					return nil, err
				}
			}
			blob, exists := files[name]
			if !exists {
				continue
			}
			if blob == "" {
				return nil, domain.Fail("SCHEMA_INVALID", "Invalid session blob.")
			}
			raw, err = s.gitClient().CatalogGit(ctx, cache, "cat-file", "blob", blob)
		}
		if err != nil {
			return nil, err
		}
		session, err := s.decodeSession(raw, p)
		if err != nil {
			return nil, err
		}
		sessions = append(sessions, session)
	}
	return sessions, nil
}

func (s *Store) indexSessions(ctx context.Context, cache, head string, op SyncOperation) error {
	if len(op.Plan.Target.Profiles) == 0 {
		return nil
	}
	root, err := os.OpenRoot(s.Directory)
	if err != nil {
		return err
	}
	defer root.Close()
	var files map[string]string
	for _, p := range op.Plan.Target.Profiles {
		name := sessionFile(p.ID, p.Current().Revision)
		raw, err := read(root, "sessions/"+name)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if _, err = s.decodeSession(raw, p); err != nil {
			return err
		}
		if files == nil {
			files, err = s.remoteSessionFiles(ctx, cache, head)
			if err != nil {
				return err
			}
		}
		if blob, exists := files[name]; exists {
			if blob == "" {
				return domain.Fail("PATH_CONFLICT", "A session path is occupied.")
			}
			other, err := s.gitClient().CatalogGit(ctx, cache, "cat-file", "blob", blob)
			if err != nil {
				return err
			}
			if strings.TrimSpace(string(raw)) != strings.TrimSpace(string(other)) {
				return domain.Fail("PATH_CONFLICT", "The shared session metadata differs. Review the profile before publishing.")
			}
			continue
		}
		if err := s.indexSyncFile(ctx, cache, op.ID, name, raw); err != nil {
			return err
		}
	}
	return nil
}
