package httpui

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"warigari/internal/adapters/storage"
	"warigari/internal/domain"
)

func TestLoginTimelineUsesLatestRunAndActualProcessCreation(t *testing.T) {
	root := t.TempDir()
	writeLoginTestLog(t, root, loginLauncherLog+".previous",
		"2026-12-08T12:00:00Z [rad1000.tmp] launcher-entered\n")
	writeLoginTestLog(t, root, loginLauncherLog,
		"2026-12-08T12:05:00Z [rad2000.tmp] launcher-entered\n"+
			"2026-12-08T12:05:01Z [rad2000.tmp] app-launch-request\n")
	writeLoginTestLog(t, root, loginProcessLog,
		"2026-12-08T12:09:00Z [rad2000.tmp] app-process-observed pid=42 created_local=2026-12-08T21:07:24.123456+09:00\n"+
			"2026-12-08T12:07:25Z [rad1000.tmp] app-process-observed pid=38 created_local=2026-12-08T12:07:25Z\n")
	writeLoginTestLog(t, root, loginUILog,
		"2026-12-08T12:07:25Z [rad2000.tmp] ui-ready\n"+
			"2026-12-08T12:07:30Z [rad2000.tmp] catalog-startup-finished state=current commit=git:0123456789012345678901234567890123456789\n"+
			"2026-12-08T12:12:30Z [rad2000.tmp] catalog-interval-finished state=failed error=ACCESS_DENIED raw=private-value\n")

	started := time.Date(2026, 12, 8, 12, 4, 58, 0, time.UTC)
	timeline := readLoginTimeline(root, &started)
	if timeline == nil || timeline.RunID != "rad2000.tmp" || len(timeline.Stages) != 6 {
		t.Fatalf("unexpected timeline: %+v", timeline)
	}
	process := timeline.Stages[2]
	if process.Kind != "app-process-observed" || process.PID != 42 || process.At.Format(time.RFC3339Nano) != "2026-12-08T12:07:24.123456Z" {
		t.Fatalf("recorded probe time instead of process creation: %+v", process)
	}
	startup, interval := timeline.Stages[4], timeline.Stages[5]
	if startup.State != "current" || startup.Commit == "" || interval.State != "failed" || interval.ErrorCode != "ACCESS_DENIED" {
		t.Fatalf("catalog evidence was not preserved: %+v, %+v", startup, interval)
	}
	newerTask := started.Add(time.Hour)
	next := readLoginTimeline(root, &newerTask)
	if next == nil || next.RunID != "" || len(next.Stages) != 0 || !next.TaskStartedAt.Equal(newerTask) {
		t.Fatalf("a newer task run was paired with old launcher records: %+v", next)
	}
}

func TestLoginTraceRecordsOnlyStartupAndFirstInterval(t *testing.T) {
	server := fixture(t)
	validator, err := domain.DefaultValidator()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	server.app.Store, err = storage.New(filepath.Join(root, "data"), validator)
	if err != nil {
		t.Fatal(err)
	}
	server.app.AutoSyncEnabled = true
	server.loginTrace = &loginTrace{folder: root, id: "rad2000.tmp"}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	done := make(chan struct{})
	go func() {
		defer close(done)
		server.runAutoSync(ctx, 20*time.Millisecond, io.Discard)
	}()
	defer func() { cancel(); <-done }()
	poll := time.NewTicker(10 * time.Millisecond)
	defer poll.Stop()
	for len(server.autoSyncStatus().Checks) < 4 {
		select {
		case <-ctx.Done():
			t.Fatal("catalog checks did not complete")
		case <-poll.C:
		}
	}
	cancel()
	<-done
	files, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer files.Close()
	var stages []string
	for _, line := range readLoginTraceLines(files, loginUILog) {
		stages = append(stages, line.Kind)
		if line.id != "rad2000.tmp" || (line.State != "" && line.State != "unconfigured") {
			t.Fatalf("unexpected launch check: %+v", line)
		}
	}
	expected := []string{"catalog-startup-started", "catalog-startup-finished", "catalog-interval-started", "catalog-interval-finished"}
	if !slices.Equal(stages, expected) {
		t.Fatalf("stages = %v, want %v", stages, expected)
	}
}

func writeLoginTestLog(t *testing.T, root, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, name), []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
}
