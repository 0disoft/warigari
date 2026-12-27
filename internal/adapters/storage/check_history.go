package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"runtime"
	"slices"
	"time"

	"warigari/internal/domain"
)

const checkHistoryFile = "automatic-checks.json"
const CheckHistoryLimit = 12

type CheckRecord struct {
	Trigger      string    `json:"trigger,omitempty"`
	Connection   string    `json:"connection,omitempty"`
	StartedAt    time.Time `json:"startedAt"`
	FinishedAt   time.Time `json:"finishedAt"`
	State        string    `json:"state"`
	Source       string    `json:"source"`
	InstanceID   string    `json:"instanceId"`
	Commit       string    `json:"commit,omitempty"`
	Version      string    `json:"version,omitempty"`
	ErrorCode    string    `json:"errorCode,omitempty"`
	ErrorMessage string    `json:"errorMessage,omitempty"`
}

// Legacy preserves the closed ui-check-history:1 record schema.
func (c CheckRecord) Legacy() CheckRecord {
	c.Trigger, c.Connection = "", ""
	return c
}

type CheckHistory struct {
	Catalog []CheckRecord `json:"catalog"`
	Archive []CheckRecord `json:"archive"`
}

type checkHistoryDocument struct {
	Version int `json:"version"`
	CheckHistory
}

func (s *Store) CheckHistory(ctx context.Context, legacyDirectory string) (CheckHistory, error) {
	var history CheckHistory
	err := s.withStoreLock(ctx, false, ".automatic-checks.lock", func(root *os.Root) error {
		var err error
		history, err = readCheckHistory(root, legacyDirectory)
		return err
	})
	return history, err
}

func (s *Store) AppendCheck(ctx context.Context, legacyDirectory, kind string, check CheckRecord) (CheckHistory, error) {
	var history CheckHistory
	err := s.withStoreLock(ctx, true, ".automatic-checks.lock", func(root *os.Root) error {
		var err error
		history, err = readCheckHistory(root, legacyDirectory)
		if err != nil {
			return err
		}
		switch kind {
		case "catalog":
			history.Catalog = appendCheckRecord(history.Catalog, check)
		case "archive":
			history.Archive = appendCheckRecord(history.Archive, check)
		default:
			return domain.Fail("INTERNAL_ERROR", "Unknown automatic check kind.")
		}
		raw, err := domain.Encode(checkHistoryDocument{Version: 1, CheckHistory: history})
		if err != nil {
			return err
		}
		return atomic(root, checkHistoryFile, raw)
	})
	return history, err
}

func appendCheckRecord(checks []CheckRecord, record CheckRecord) []CheckRecord {
	if slices.ContainsFunc(checks, func(check CheckRecord) bool {
		return record.InstanceID == check.InstanceID && record.StartedAt.Equal(check.StartedAt)
	}) {
		return checks
	}
	checks = append(checks, record)
	slices.SortStableFunc(checks, func(a, b CheckRecord) int { return b.StartedAt.Compare(a.StartedAt) })
	return checks[:min(len(checks), CheckHistoryLimit)]
}

func readCheckHistory(root *os.Root, legacyDirectory string) (CheckHistory, error) {
	if root != nil {
		raw, err := read(root, checkHistoryFile)
		if err == nil {
			var document checkHistoryDocument
			dec := json.NewDecoder(bytes.NewReader(raw))
			dec.DisallowUnknownFields()
			if _, parseErr := domain.Parse(raw); parseErr != nil || dec.Decode(&document) != nil || document.Version != 1 || document.Archive == nil ||
				document.Catalog == nil || len(document.Catalog) > CheckHistoryLimit || len(document.Archive) > CheckHistoryLimit {
				return CheckHistory{}, domain.Fail("SCHEMA_INVALID", "The automatic check history could not be read.")
			}
			return document.CheckHistory, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return CheckHistory{}, err
		}
	}
	return CheckHistory{Catalog: legacyCatalogChecks(legacyDirectory), Archive: []CheckRecord{}}, nil
}

var legacyCatalogCheckFile = regexp.MustCompile(`^catalog-checks-[0-9]{1,5}\.json$`)

func legacyCatalogChecks(path string) []CheckRecord {
	checks := []CheckRecord{}
	if path == "" {
		return checks
	}
	info, err := os.Lstat(path)
	if err != nil || !info.IsDir() || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
		return checks
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return checks
	}
	defer root.Close()
	entries, err := list(root, ".")
	if err != nil {
		return checks
	}
	for _, entry := range entries {
		if !legacyCatalogCheckFile.MatchString(entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err != nil || info.Size() > 4096 || !info.Mode().IsRegular() {
			continue
		}
		raw, err := read(root, entry.Name())
		var old struct {
			Version int           `json:"version"`
			Checks  []CheckRecord `json:"checks"`
		}
		if err != nil || json.Unmarshal(raw, &old) != nil || old.Version != 1 || len(old.Checks) > CheckHistoryLimit {
			continue
		}
		for _, check := range old.Checks {
			check.Source = "unknown"
			if !check.StartedAt.IsZero() && !check.FinishedAt.Before(check.StartedAt) && check.InstanceID != "" && check.State != "" {
				checks = appendCheckRecord(checks, check)
			}
		}
	}
	return checks
}
