package httpui

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"warigari/internal/adapters/storage"
	"warigari/internal/adapters/updates"
	"warigari/internal/domain"
)

func TestArchiveCheckHistoryKeepsStartupAndScheduledResults(t *testing.T) {
	server := fixture(t)
	validator, err := domain.DefaultValidator()
	if err != nil {
		t.Fatal(err)
	}
	server.app.Store, err = storage.New(filepath.Join(t.TempDir(), "data"), validator)
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	server.runArchiveUpdateChecks(ctx, io.Discard, 5*time.Millisecond, func(context.Context) (updates.Status, error) {
		count++
		if count == 1 {
			return updates.Status{State: "current", Installed: "0.22.0"}, nil
		}
		if count == 2 {
			return updates.Status{Installed: "0.22.0"}, domain.Fail("ACCESS_DENIED", "Fixture network failure.")
		}
		return updates.Status{State: "upgraded", Installed: "0.23.0"}, nil
	})
	saved, err := server.app.ReadCheckHistory(t.Context())
	if err != nil || len(saved.Archive) != 3 {
		t.Fatalf("expected three durable observations: %+v, %v", saved, err)
	}
	upgrade, failure, startup := saved.Archive[0], saved.Archive[1], saved.Archive[2]
	if startup.Source != "startup" || startup.State != "current" ||
		failure.Source != "interval" || failure.State != "failed" || failure.ErrorCode != "ACCESS_DENIED" ||
		upgrade.State != "upgraded" || upgrade.Version != "0.23.0" || upgrade.Source != "interval" {
		t.Fatalf("unexpected check results: %+v", saved.Archive)
	}
	for _, check := range saved.Archive {
		if check.InstanceID != server.instance || check.FinishedAt.Before(check.StartedAt) {
			t.Fatalf("invalid check evidence: %+v", check)
		}
	}
}

func TestCatalogManualCheckIsNotRecordedAsScheduled(t *testing.T) {
	server := fixture(t)
	validator, err := domain.DefaultValidator()
	if err != nil {
		t.Fatal(err)
	}
	server.app.Store, err = storage.New(filepath.Join(t.TempDir(), "data"), validator)
	if err != nil {
		t.Fatal(err)
	}
	server.app.AutoSyncEnabled = true
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	done := make(chan struct{})
	go func() {
		defer close(done)
		server.runAutoSync(ctx, time.Hour, io.Discard)
	}()
	defer func() { cancel(); <-done }()

	ticker := time.NewTicker(20 * time.Millisecond)
	defer ticker.Stop()
	waitChecks := func(count int) []storage.CheckRecord {
		t.Helper()
		for {
			status := server.autoSyncStatus()
			if len(status.Checks) >= count {
				return status.Checks
			}
			select {
			case <-ctx.Done():
				t.Fatalf("only %d checks finished", len(status.Checks))
			case <-ticker.C:
			}
		}
	}
	waitChecks(1)
	server.triggerAutoSync()
	results := waitChecks(2)
	if results[0].Source != "manual" || results[1].Source != "startup" ||
		results[0].InstanceID != results[1].InstanceID {
		t.Fatalf("trigger classification was lost: %+v", results)
	}
	if _, err := os.Stat(server.app.Store.Directory); !os.IsNotExist(err) {
		t.Fatalf("an unconfigured check initialized catalog data: %v", err)
	}
}

func TestCatalogCheckEvidenceIsScopedAndPreservesLegacyRecords(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	target := domain.Sync{Branch: "main", Account: "private-account", Transport: "https"}
	connection := storage.CatalogConnection(target)
	sha := "git:updated"
	target.RemoteRevision = &sha
	if connection == "" || storage.CatalogConnection(target) != connection {
		t.Fatal("commit movement changed the destination")
	}
	target.Branch = "other"
	other := storage.CatalogConnection(target)
	if connection == other {
		t.Fatal("branch change reused a connection")
	}
	live := autoSyncActivity{InstanceID: "run", State: "failed"}
	for i, source := range []string{"startup", "retry", "interval"} {
		at := start.Add([]time.Duration{0, time.Minute, 5 * time.Minute}[i])
		row := storage.CheckRecord{StartedAt: at, FinishedAt: at, Source: source, Trigger: source, InstanceID: "run", Connection: connection, State: "waiting"}
		if source == "retry" {
			row.Source = "interval"
			row.State = "current"
		}
		if source == "interval" {
			row.State = "failed"
		}
		live.Checks = append([]storage.CheckRecord{row}, live.Checks...)
	}
	live.Checks = append(live.Checks, storage.CheckRecord{InstanceID: "run", State: "current", Source: "interval"})
	view := scopeCatalogChecks(live, connection, true)
	if view.LastAttempt == nil || view.LastSuccess == nil || view.LastAttempt.State != "failed" ||
		view.LastSuccess.Trigger != "retry" || view.LastSuccess.Source != "interval" ||
		view.Checks[3].Trigger != "unknown" || live.Checks[3].Trigger != "" {
		t.Fatalf("wrong detailed evidence: %+v", view)
	}
	for _, id := range []string{other, ""} {
		v := scopeCatalogChecks(live, id, true)
		if v.LastSuccess != nil || v.LastAttempt != nil || v.State != "waiting" {
			t.Fatal("prior connection leaked into the current result")
		}
	}
	live.InstanceID = "restarted"
	if v := scopeCatalogChecks(live, connection, true); v.LastAttempt != nil || v.LastSuccess != nil {
		t.Fatal("inherited the prior process's result")
	}
	legacy := scopeCatalogChecks(live, connection, false)
	if legacy.Connection != "" || legacy.Checks[1].Trigger != "" || legacy.Checks[1].Connection != "" || legacy.Checks[1].Source != "interval" {
		t.Fatal("v1 evidence changed")
	}
}
