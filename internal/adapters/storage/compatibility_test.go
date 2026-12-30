package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"warigari/internal/domain"

	"github.com/gofrs/flock"
)

func TestUpgradeBacksUpSnapshotWithoutConsumingPlans(t *testing.T) {
	s, _, workspace := registeredFixture(t)
	ctx := context.Background()
	id := addCategory(t, s, workspace, "Before", nil)
	plan, err := s.Prepare(ctx, change("category.rename", workspace, map[string]any{
		"categoryId": id, "name": "After",
	}), true)
	if err != nil || plan.Plan.State != "ready" {
		t.Fatalf("save a pending plan: %s, %v", plan.Plan.State, err)
	}
	statePath := filepath.Join(s.Directory, "state.json")
	before, err := os.ReadFile(statePath)
	if err != nil {
		t.Fatal(err)
	}
	// Publishing state already creates this snapshot. Force the upgrade
	// itself to validate the existing bytes and then recreate a missing copy.
	backupPath := filepath.Join(s.Directory, snapshotName(domain.Digest(before)))
	damaged := []byte("damaged immutable snapshot")
	if err := os.WriteFile(backupPath, damaged, 0600); err != nil {
		t.Fatal(err)
	}
	err = s.WithUpgrade(ctx, func(*string) error {
		t.Fatal("installation started despite a damaged snapshot")
		return nil
	})
	requireCode(t, err, "IO_FAILED")
	for path, want := range map[string][]byte{statePath: before, backupPath: damaged} {
		if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, want) {
			t.Fatalf("failed upgrade changed %s: %v", path, err)
		}
	}
	if err := os.Remove(backupPath); err != nil {
		t.Fatal(err)
	}
	installCalls := 0
	if err := s.WithUpgrade(ctx, func(backup *string) error {
		installCalls++
		if backup == nil || *backup != filepath.Base(snapshotName(domain.Digest(before))) {
			t.Fatalf("backup does not identify the pre-upgrade state: %v", backup)
		}
		copied, err := os.ReadFile(filepath.Join(s.Directory, snapshotName(domain.Digest(before))))
		if err != nil || !bytes.Equal(before, copied) {
			t.Fatalf("upgrade backup does not contain the original snapshot: %v", err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if installCalls != 1 {
		t.Fatalf("expected one installation after backup recovery, got %d", installCalls)
	}
	s.Fault = func(point string) error {
		if point == "before-file-move" {
			return errors.New("simulated interruption")
		}
		return nil
	}
	if _, err = s.Apply(ctx, plan.Plan.ID, domain.ID("req"), domain.Hash("apply pre-upgrade plan")); err == nil {
		t.Fatal("interruption missing")
	}
	s.Fault = nil
	err = s.WithUpgrade(ctx, func(*string) error {
		t.Fatal("upgrade proceeded with an interrupted operation")
		return nil
	})
	requireCode(t, err, "STATE_LOCKED")
	if _, err := s.Operate(ctx, plan.File.OperationID, "resume"); err != nil {
		t.Fatal(err)
	}
}

func TestFutureCoordinationMetadataBlocksWritesAndRecovery(t *testing.T) {
	for _, name := range []string{"device", "pending-write", "workspace-plan"} {
		t.Run(name, func(t *testing.T) {
			s, root := fixtureStore(t)
			ctx := context.Background()
			r, err := s.Execute(ctx, change("workspace.create", "", map[string]any{"name": "Default", "root": root}))
			if err != nil {
				t.Fatal(err)
			}
			backups, _ := s.Backups(ctx)
			file := ""
			var object map[string]any
			switch name {
			case "device":
				file = filepath.Join(s.Directory, "device.json")
			case "pending-write":
				file = filepath.Join(s.Directory, "pending.json")
				raw, _ := domain.Encode(Pending{"warigari.pending-write", 1, nil, domain.Hash("target")})
				_ = os.WriteFile(file, raw, 0600)
			case "workspace-plan":
				plans, _ := s.Plans(ctx)
				file = filepath.Join(s.Directory, "plans", plans[0].Plan.ID+".json")
			}
			raw, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			_ = json.Unmarshal(raw, &object)
			if name == "workspace-plan" {
				object["plan"].(map[string]any)["schemaVersion"] = 2
			} else {
				object["schemaVersion"] = 2
			}
			future, _ := json.Marshal(object)
			if err = os.WriteFile(file, future, 0600); err != nil {
				t.Fatal(err)
			}
			_, err = s.Execute(ctx, change("workspace.select", r.WorkspaceID, map[string]any{}))
			requireCode(t, err, "SCHEMA_UNSUPPORTED")
			_, err = s.Restore(ctx, backups[0]["id"].(string), nil, false)
			requireCode(t, err, "SCHEMA_UNSUPPORTED")
			actual, _ := os.ReadFile(file)
			if string(actual) != string(future) {
				t.Fatal("future evidence changed")
			}
		})
	}
}

func TestInvalidDraftDoesNotPoisonFutureOperations(t *testing.T) {
	s, root := fixtureStore(t)
	ctx := context.Background()
	_, err := s.Prepare(ctx, change("workspace.create", "", map[string]any{"name": strings.Repeat("x", 161), "root": root}), true)
	if err == nil {
		t.Fatal("invalid catalog draft accepted")
	}
	if _, err = s.Execute(ctx, change("workspace.create", "", map[string]any{"name": "Default", "root": root})); err != nil {
		t.Fatal("invalid plan was saved", err)
	}
}

func TestLockWaitCanBeCancelledWithoutPublishing(t *testing.T) {
	s, root := fixtureStore(t)
	ctx := context.Background()
	if err := os.MkdirAll(s.Directory, 0700); err != nil {
		t.Fatal(err)
	}
	lock := flock.New(filepath.Join(s.Directory, ".lock"))
	if err := lock.Lock(); err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	_, err := s.Execute(cancelled, change("workspace.create", "", map[string]any{"name": "Default", "root": root}))
	requireCode(t, err, "CANCELLED")
	if _, err = os.Stat(filepath.Join(s.Directory, "state.json")); !os.IsNotExist(err) {
		t.Fatal("cancelled lock wait published state")
	}
}
