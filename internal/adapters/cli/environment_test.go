package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"warigari/internal/adapters/storage"
	"warigari/internal/application"
)

func TestEnvironmentCLIApprovalAndManagedRuntime(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	data := filepath.Join(base, "data")
	root := filepath.Join(base, "projects")
	project := filepath.Join(root, "app")
	if err := os.MkdirAll(project, 0700); err != nil {
		t.Fatal(err)
	}
	suffix := ""
	if runtime.GOOS == "windows" {
		suffix = ".exe"
	}
	manager := filepath.Join(base, "mise"+suffix)
	if out, err := exec.CommandContext(t.Context(), "go", "build", "-o", manager, "./testdata/mise.go").CombinedOutput(); err != nil {
		t.Fatalf("build fixture: %v %s", err, out)
	}
	t.Setenv("WARIGARI_DATA_DIR", data)
	t.Setenv("WARIGARI_WORKSPACE", "")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	git := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = project
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	git("init", "--initial-branch=main")
	git("remote", "add", "origin", "https://github.com/example/app.git")
	if err := os.WriteFile(filepath.Join(project, ".node-version"), []byte("22\n"), 0600); err != nil {
		t.Fatal(err)
	}
	git("add", ".node-version")
	git("-c", "user.name=Fixture", "-c", "user.email=test@example.invalid", "commit", "-m", "initial")

	app := application.New()
	app.Lookup = func(name string) (string, error) {
		switch name {
		case "mise":
			return manager, nil
		case "node":
			return "", exec.ErrNotFound
		}
		return exec.LookPath(name)
	}
	run := func(wantError string, args ...string) json.RawMessage {
		t.Helper()
		var out, diagnostics bytes.Buffer
		code := Execute(t.Context(), append(args, "--json", "--non-interactive"), strings.NewReader(""), &out, &diagnostics, app)
		var result struct {
			OK     bool
			Errors []application.Problem
			Data   json.RawMessage
		}
		if err := json.Unmarshal(out.Bytes(), &result); err != nil {
			t.Fatalf("%v: %v %s %s", args, err, out.String(), diagnostics.String())
		}
		if wantError == "" {
			if code != 0 || !result.OK {
				t.Fatalf("%v: %d %s", args, code, out.String())
			}
		} else if code == 0 || result.OK || len(result.Errors) == 0 || result.Errors[0].Code != wantError {
			t.Fatalf("expected %s, got %d %s", wantError, code, out.String())
		}
		return result.Data
	}
	var created struct{ Receipt struct{ WorkspaceID string } }
	if err := json.Unmarshal(run("", "workspace", "create", "--root", root, "--yes"), &created); err != nil || created.Receipt.WorkspaceID == "" {
		t.Fatal("missing workspace receipt", err)
	}
	ws := created.Receipt.WorkspaceID
	run("", "repo", "add", "--workspace", ws, "--path", "app", "--category", "root", "--yes")
	var catalog struct{ Repositories []struct{ ID string } }
	if err := json.Unmarshal(run("", "repo", "list", "--workspace", ws), &catalog); err != nil || len(catalog.Repositories) != 1 {
		t.Fatal("expected one registered project", err)
	}
	env := func(wantError, command string, flags ...string) storage.EnvironmentReport {
		t.Helper()
		args := []string{"environment", command, "--workspace", ws, "--repo", catalog.Repositories[0].ID}
		raw := run(wantError, append(args, flags...)...)
		var report storage.EnvironmentReport
		if wantError == "" {
			if err := json.Unmarshal(raw, &report); err != nil || len(report.Actions) != 1 {
				t.Fatalf("invalid report: %s %v", raw, err)
			}
		}
		return report
	}
	const choice = "node@22.14.0"
	plan := env("", "plan", "--tool", choice)
	dest := filepath.Join(data, "runtimes")
	if plan.Review == "" || plan.Destination != dest || plan.Manager != manager || plan.Actions[0].State != "install" || plan.Ready != 0 {
		t.Fatalf("unexpected plan: %+v", plan)
	}
	env("USER_SELECTION_REQUIRED", "apply", "--tool", choice, "--review", plan.Review)
	env("PLAN_STALE", "apply", "--tool", "node@22.15.0", "--review", plan.Review, "--yes")
	if _, err := os.Stat(dest); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("unexpected runtime directory before approval: %v", err)
	}
	installed := env("", "apply", "--tool", choice, "--review", plan.Review, "--yes")
	executable := filepath.Join(dest, "installs", "node", "22.14.0", "bin", "node"+suffix)
	for _, report := range []storage.EnvironmentReport{installed, env("", "verify")} {
		action := report.Actions[0]
		if action.State != "managed" || action.Executable != executable || action.Version != "22.14.0" || report.Ready != 1 {
			t.Fatalf("missing verified runtime: %+v", report)
		}
	}
	env("PLAN_STALE", "apply", "--tool", choice, "--review", plan.Review, "--yes")
	// A directory named for a higher matching version is not proof of that version.
	if err := os.Rename(filepath.Join(dest, "installs", "node", "22.14.0"), filepath.Join(dest, "installs", "node", "22.15.0")); err != nil {
		t.Fatal(err)
	}
	if report := env("", "verify"); report.Ready != 0 || report.Actions[0].State != "manual" {
		t.Fatalf("accepted a mismatched executable: %+v", report)
	}
}
