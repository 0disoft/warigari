package application

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"warigari/internal/adapters/updates"
	"warigari/internal/domain"
)

func TestArchiveUpgradeChecksTargetBeforeInstallation(t *testing.T) {
	latest, reviewed := "0.1.0-dev.4", "0.1.0-dev.3"
	status := updates.Status{
		Installed: "0.1.0-dev.2", Latest: &latest, State: "available", CheckedAt: "2026-01-01T12:00:00Z",
	}
	_, err := applyArchiveObservation(status, &reviewed, func() (string, *string, error) {
		t.Fatal("archive installation was invoked after the reviewed target changed")
		return "", nil, nil
	})
	var fault *domain.Fault
	if !errors.As(err, &fault) || fault.Code != "PLAN_STALE" {
		t.Fatalf("wanted stale target, got %v", err)
	}
}

func TestArchiveUpgradeRequiresReviewAcrossMajorVersions(t *testing.T) {
	latest := "1.0.0"
	status := updates.Status{Installed: "0.22.0", Latest: &latest, State: "available"}
	check, err := applyArchiveObservation(status, nil, func() (string, *string, error) {
		t.Fatal("an automatic update invoked installation across a major version")
		return "", nil, nil
	})
	if err != nil || check.State != "available" || check.Installed != status.Installed {
		t.Fatalf("automatic major update: %+v, %v", check, err)
	}
	explicit, err := applyArchiveObservation(status, &latest, func() (string, *string, error) {
		return latest, nil, nil
	})
	if err != nil || explicit.State != "upgraded" || explicit.Installed != latest || !explicit.RestartRequired {
		t.Fatalf("reviewed major update: %+v, %v", explicit, err)
	}
}

func TestArchiveUpgradeReturnsTypedInstalledStatus(t *testing.T) {
	latest, backup := "0.1.0-dev.3", "snapshot-before-upgrade.json"
	status := updates.Status{
		Installed: "0.1.0-dev.2", Latest: &latest, State: "available", CheckedAt: "2026-01-01T12:00:00Z",
	}
	applied, err := applyArchiveObservation(status, &latest, func() (string, *string, error) {
		return latest, &backup, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if applied.State != "upgraded" || applied.Installed != latest || applied.Previous != status.Installed ||
		applied.Latest == nil || *applied.Latest != latest || applied.BackupID == nil || *applied.BackupID != backup ||
		!applied.RestartRequired || applied.CheckedAt != status.CheckedAt {
		t.Fatalf("unexpected update result: %+v", applied)
	}
	v, err := domain.DefaultValidator()
	if err != nil {
		t.Fatal(err)
	}
	if err := v.CheckTyped("update-status", applied, nil); err != nil {
		t.Fatal(err)
	}
}

func TestArchiveUpgradePreservesObservationUntilReplacementSucceeds(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "installed.exe")
	staged := filepath.Join(dir, "staged.exe")
	write := func(path, content string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(content), 0700); err != nil {
			t.Fatal(err)
		}
	}
	write(target, "old")
	write(staged, "new")
	identity, err := archiveTargetIdentity(target)
	if err != nil {
		t.Fatal(err)
	}
	// Replace the file after review while keeping the previous inode alive.
	if err := os.Rename(target, target+".old"); err != nil {
		t.Fatal(err)
	}
	write(target, "concurrent replacement")
	latest := "1.2.1"
	observed := updates.Status{Installed: "1.2.0", Latest: &latest, State: "available", CheckedAt: "2026-01-01T12:00:00Z"}
	calls := 0
	install := func() (string, *string, error) {
		calls++
		// applyArchiveCandidate returns the candidate version even on failure.
		return latest, nil, updates.PublishExecutable(target, staged, identity, observed.Installed)
	}
	failed, err := applyArchiveObservation(observed, nil, install)
	var fault *domain.Fault
	if calls != 1 || !errors.As(err, &fault) || fault.Code != "PLAN_STALE" || !reflect.DeepEqual(failed, observed) {
		t.Fatalf("failed replacement changed the observation: calls=%d status=%+v err=%v", calls, failed, err)
	}
	assertReleaseFile(t, target, []byte("concurrent replacement"))
	assertReleaseFile(t, staged, []byte("new"))

	identity, err = archiveTargetIdentity(target)
	if err != nil {
		t.Fatal(err)
	}
	applied, err := applyArchiveObservation(failed, &latest, install)
	if err != nil || calls != 2 || applied.State != "upgraded" || applied.Installed != latest ||
		applied.Previous != observed.Installed || !applied.RestartRequired {
		t.Fatalf("reviewed retry: calls=%d status=%+v err=%v", calls, applied, err)
	}
	assertReleaseFile(t, target, []byte("new"))
}
