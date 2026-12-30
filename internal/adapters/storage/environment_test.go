package storage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func environmentFixtureTools() EnvironmentTools {
	return EnvironmentTools{
		Available: map[string]string{"git": "available", "gh": "missing", "ssh": "missing"},
		Lookup:    func(string) (string, error) { return "", os.ErrNotExist },
		Probe: func(context.Context, string, string) ToolVersionReadiness {
			return ToolVersionReadiness{State: "missing"}
		},
		Manager: func(string) string { return "mise" },
	}
}

func TestEnvironmentApprovalAndRetry(t *testing.T) {
	ctx := t.Context()
	s, root, ws, id := gitWorkspace(t)
	dir := filepath.Join(root, "project")
	write := func(file, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, file), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(".node-version", "22.14.0")
	write(".python-version", "3.12.6")
	tools := environmentFixtureTools()
	installed := map[string]string{}
	var calls []string
	tools.Managed = func(ctx context.Context, root, dest, name, v string) string {
		return installed[name+"@"+v]
	}
	tools.Install = func(ctx context.Context, manager, dest, name, v string) error {
		if manager != "mise" || dest != filepath.Join(s.Directory, "runtimes") {
			t.Fatal("unexpected destination")
		}
		calls = append(calls, name)
		if name == "python" && len(calls) == 2 {
			return errors.New("offline")
		}
		installed[name+"@"+v] = "managed/" + name
		return nil
	}
	opts := EnvironmentOptions{IDs: []string{id}}
	plan := func() EnvironmentReport {
		t.Helper()
		report, err := s.Environment(ctx, ws, opts, tools)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Validator.CheckTyped("environment", report, nil); err != nil {
			t.Fatal(err)
		}
		opts.Review = report.Review
		return report
	}
	if p := plan(); len(p.Actions) != 2 || p.Ready != 0 || len(calls) != 0 {
		t.Fatalf("plan %+v", p)
	}
	write(".node-version", "22.15.0")
	_, err := s.ApplyEnvironment(ctx, ws, opts, tools)
	requireCode(t, err, "PLAN_STALE")
	plan()
	partial, err := s.ApplyEnvironment(ctx, ws, opts, tools)
	requireCode(t, err, "PARTIAL_FAILURE")
	if !strings.Contains(err.Error(), "python@3.12.6") || strings.Contains(err.Error(), "node@") {
		t.Fatalf("incorrect failed runtime: %v", err)
	}
	if partial.Actions[0].State != "managed" || partial.Actions[1].State != "failed" {
		t.Fatalf("partial: %+v", partial)
	}
	plan()
	done, err := s.ApplyEnvironment(ctx, ws, opts, tools)
	if err != nil || done.Ready != 1 || !slices.Equal(calls, []string{"node", "python", "python"}) {
		t.Fatalf("retry %+v calls %v %v", done, calls, err)
	}
	plan()
	_, err = s.ApplyEnvironment(ctx, ws, opts, tools)
	requireCode(t, err, "PLAN_BLOCKED")
	opts.Versions = []string{"node@18.0.0"}
	_, err = s.Environment(ctx, ws, opts, tools)
	requireCode(t, err, "INVALID_ARGUMENT")
}

func TestEnvironmentManifestAndCredentials(t *testing.T) {
	s, dir, ws, id, _ := handoffFixture(t)
	ctx := t.Context()
	manifest, err := s.CaptureRestoreManifest(ctx, ws, []string{id})
	if err != nil {
		t.Fatal(err)
	}
	tools := environmentFixtureTools()
	opts := EnvironmentOptions{Manifest: &manifest}
	report, err := s.Environment(ctx, ws, opts, tools)
	if err != nil || report.Ready != 1 || report.Checks[0].Expected == "" {
		t.Fatalf("verify %+v %v", report, err)
	}
	gitFixture(t, dir, "commit", "--allow-empty", "-m", "drift")
	opts.Names = []string{"REQUIRED_ENTRY"}
	report, err = s.Environment(ctx, ws, opts, tools)
	if err != nil || report.Ready != 0 || !slices.Equal(report.Checks[0].Issues, []string{"commit", "credential"}) {
		t.Fatalf("drift %+v %v", report, err)
	}
}

func TestEnvironmentApplyRequiresReviewedInstallTargets(t *testing.T) {
	s, root, ws, id := gitWorkspace(t)
	file := filepath.Join(root, "project", ".node-version")
	if err := os.WriteFile(file, []byte("22.14.0"), 0600); err != nil {
		t.Fatal(err)
	}
	tools := environmentFixtureTools()
	tools.Install = func(context.Context, string, string, string, string) error {
		if err := os.Remove(file); err != nil {
			t.Fatal(err)
		}
		return nil
	}
	opts := EnvironmentOptions{IDs: []string{id}}
	plan, err := s.Environment(t.Context(), ws, opts, tools)
	if err != nil || len(plan.Actions) != 1 || plan.Actions[0].State != "install" {
		t.Fatalf("expected one pending installation: %+v, %v", plan.Actions, err)
	}
	opts.Review = plan.Review
	_, err = s.ApplyEnvironment(t.Context(), ws, opts, tools)
	requireCode(t, err, "PLAN_STALE")
}

func TestEnvironmentLockfileOrder(t *testing.T) {
	project := func(id string, tool ProjectTool) ProjectReadiness {
		return ProjectReadiness{ID: id, Environment: &ProjectEnvironment{
			State: "inspected", Sources: []ProjectToolSource{{Tools: []ProjectTool{tool}}},
		}}
	}
	lock := project("lock", ProjectTool{Name: "bun", Directive: "lockfile", Command: "found", Versions: []string{"*"}})
	pin := project("pin", ProjectTool{Name: "bun", Directive: "packageManager", Command: "found", Versions: []string{"1.2.3"},
		VersionCheck: &ToolVersionReadiness{State: "match", Installed: "1.2.3"}})
	for _, rows := range [][]ProjectReadiness{{lock, pin}, {pin, lock}, {lock}} {
		report := EnvironmentReport{Readiness: Readiness{Projects: rows}, Groups: RuntimeGroups(rows), Manager: "mise"}
		if err := report.planTools(t.Context(), "", []string{"bun@1.2.3"}, EnvironmentTools{}); err != nil {
			t.Fatal(err)
		}
		want := "available"
		if len(rows) == 1 {
			want = "install"
		}
		if len(report.Actions) != 1 || report.Actions[0].State != want {
			t.Errorf("first %s, count %d: got %+v, want %s", rows[0].ID, len(rows), report.Actions, want)
		}
	}
}

func TestEnvironmentInstallFailureReasons(t *testing.T) {
	s, root, ws, id := gitWorkspace(t)
	for file, content := range map[string]string{".node-version": "22.14.0", ".python-version": "3.12.6"} {
		if err := os.WriteFile(filepath.Join(root, "project", file), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	tools := environmentFixtureTools()
	tools.Install = func(_ context.Context, _, _, name, _ string) error {
		if name == "node" {
			return context.DeadlineExceeded
		}
		return nil
	}
	opts := EnvironmentOptions{IDs: []string{id}}
	plan, err := s.Environment(t.Context(), ws, opts, tools)
	if err != nil {
		t.Fatal(err)
	}
	opts.Review = plan.Review
	report, err := s.ApplyEnvironment(t.Context(), ws, opts, tools)
	requireCode(t, err, "PARTIAL_FAILURE")
	if !strings.Contains(err.Error(), "node@22.14.0: mise timed out") || !strings.Contains(err.Error(), "python@3.12.6: version verification failed") {
		t.Fatalf("lost install or verification cause: %v", err)
	}
	if len(report.Actions) != 2 || report.Actions[0].State != "failed" || report.Actions[1].State != "failed" || report.Review != "" {
		t.Fatalf("unexpected result: %+v", report)
	}
}

func TestEnvironmentRangeDistinguishesMissingAndUnreadableInventory(t *testing.T) {
	s, root, ws, id := gitWorkspace(t)
	if err := os.WriteFile(filepath.Join(root, "project", ".node-version"), []byte("22"), 0600); err != nil {
		t.Fatal(err)
	}
	tools := environmentFixtureTools()
	tools.Managed = func(_ context.Context, _, dest, tool, version string) string {
		return filepath.Join(dest, "installs", tool, version, "bin", tool)
	}
	opts := EnvironmentOptions{IDs: []string{id}}
	initial, err := s.Environment(t.Context(), ws, opts, tools)
	if err != nil || len(initial.Actions) != 1 || initial.Actions[0].State != "manual" || initial.Review == "" {
		t.Fatalf("first use should allow version selection: %+v, %v", initial.Actions, err)
	}
	inventory := filepath.Join(s.Directory, "runtimes", "installs", "node")
	if err := os.MkdirAll(filepath.Dir(inventory), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(inventory, []byte("not a directory"), 0600); err != nil {
		t.Fatal(err)
	}
	broken, err := s.Environment(t.Context(), ws, opts, tools)
	requireCode(t, err, "IO_FAILED")
	if broken.Review != "" || !strings.Contains(err.Error(), "node") {
		t.Fatalf("unexpected approval or missing tool name: %q, %v", broken.Review, err)
	}
	if err := os.Remove(inventory); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(inventory, "22.14.0"), 0700); err != nil {
		t.Fatal(err)
	}
	recovered, err := s.Environment(t.Context(), ws, opts, tools)
	if err != nil || len(recovered.Actions) != 1 || recovered.Actions[0].State != "managed" || recovered.Actions[0].Version != "22.14.0" {
		t.Fatalf("retry after repair: %+v, %v", recovered.Actions, err)
	}
}
