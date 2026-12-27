package storage

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"warigari/internal/domain"
)

func TestCheckHistoryMigratesLegacyPortsAndSurvivesReopen(t *testing.T) {
	ctx := t.Context()
	validator, err := domain.DefaultValidator()
	if err != nil {
		t.Fatal(err)
	}
	data, legacy := t.TempDir(), t.TempDir()
	if err := os.Chmod(legacy, 0700); err != nil {
		t.Fatal(err)
	}
	s, err := New(data, validator)
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	makeCheck := func(i int, instance, source string) CheckRecord {
		return CheckRecord{InstanceID: instance, State: "current", Source: source,
			StartedAt: start.Add(time.Duration(i) * time.Minute), FinishedAt: start.Add(time.Duration(i)*time.Minute + time.Second)}
	}
	for port, records := range map[string][]CheckRecord{
		"49204": {makeCheck(0, "old", "")},
		"49205": {makeCheck(0, "old", ""), makeCheck(1, "old", "")},
	} {
		raw, err := json.Marshal(map[string]any{"version": 1, "checks": records})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(legacy, "catalog-checks-"+port+".json"), raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	old, err := s.CheckHistory(ctx, legacy)
	if err != nil || len(old.Catalog) != 2 || old.Catalog[0].Source != "unknown" ||
		!old.Catalog[0].StartedAt.Equal(makeCheck(1, "old", "").StartedAt) {
		t.Fatalf("legacy checks: %+v, %v", old, err)
	}
	if _, err := os.Stat(filepath.Join(data, checkHistoryFile)); !os.IsNotExist(err) {
		t.Fatalf("read created a check history document: %v", err)
	}
	var writers sync.WaitGroup
	for _, kind := range []string{"catalog", "archive"} {
		writers.Go(func() {
			for i := 2; i < 18; i++ {
				source := "interval"
				if i == 2 {
					source = "startup"
				}
				if _, err := s.AppendCheck(ctx, legacy, kind, makeCheck(i, "new", source)); err != nil {
					t.Error(err)
					return
				}
			}
		})
	}
	writers.Wait()
	reopened, err := New(data, validator)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := reopened.CheckHistory(ctx, "")
	if err != nil || len(saved.Catalog) != CheckHistoryLimit || len(saved.Archive) != CheckHistoryLimit ||
		saved.Catalog[0].InstanceID != "new" || !saved.Archive[0].StartedAt.Equal(makeCheck(17, "new", "").StartedAt) {
		t.Fatalf("saved checks: %+v, %v", saved, err)
	}
	other, err := New(t.TempDir(), validator)
	if err != nil {
		t.Fatal(err)
	}
	isolated, err := other.CheckHistory(ctx, "")
	if err != nil || len(isolated.Catalog) != 0 || len(isolated.Archive) != 0 {
		t.Fatalf("different profile reported another profile's checks: %+v, %v", isolated, err)
	}
}

func TestCheckHistoryDoesNotReplaceUnreadableDocument(t *testing.T) {
	data := t.TempDir()
	v, err := domain.DefaultValidator()
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(data, v)
	if err != nil {
		t.Fatal(err)
	}
	document := filepath.Join(data, checkHistoryFile)
	original := `{"version":99,"catalog":[],"archive":[]}`
	if err := os.WriteFile(document, []byte(original), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AppendCheck(t.Context(), "", "archive", CheckRecord{}); err == nil {
		t.Fatal("unsupported history was accepted")
	}
	raw, err := os.ReadFile(document)
	if err != nil || string(raw) != original {
		t.Fatalf("unsupported history was altered: %s, %v", raw, err)
	}
}

func TestCheckHistoryPreservesUnrecognizedData(t *testing.T) {
	validator, err := domain.DefaultValidator()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	store, err := New(dir, validator)
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, checkHistoryFile)
	for _, raw := range []string{
		`{"version":1,"catalog":[],"archive":[],"future":true}`,
		`{"version":1,"catalog":[{"future":true}],"archive":[]}`,
		`{"version":2,"catalog":[],"archive":[]}`,
	} {
		if err := os.WriteFile(file, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		_, err := store.AppendCheck(t.Context(), "", "catalog", CheckRecord{})
		requireCode(t, err, "SCHEMA_INVALID")
		if data, err := os.ReadFile(file); err != nil || string(data) != raw {
			t.Fatal("automatic check history overwritten", err)
		}
	}
}
