package storage

import (
	"context"
	"encoding/json"
	"github.com/gofrs/flock"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"warigari/internal/domain"
)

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
