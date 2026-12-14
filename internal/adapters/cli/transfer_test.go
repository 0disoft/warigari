package cli

import (
	"bytes"
	"encoding/json"

	"os"
	"os/exec"
	"path/filepath"

	"strings"
	"testing"

	"warigari/internal/adapters/storage"
	"warigari/internal/application"
)

func TestOfflineCLI(t *testing.T) {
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

	var migration storage.CatalogMigration
	if err = json.Unmarshal(run("", "catalog", "migrate"), &migration); err != nil || migration.Review == "" {
		t.Fatal("missing migration review", err)
	}
	run("", "catalog", "migrate", "--expect-review", migration.Review, "--yes")
	file := filepath.Join(base, "move.warigari")
	reviewed := func(args ...string) {
		t.Helper()
		var preview struct{ Review string }
		if err := json.Unmarshal(run("", args...), &preview); err != nil || preview.Review == "" {
			t.Fatal("missing review", err)
		}
		run("USER_SELECTION_REQUIRED", append(args, "--review", preview.Review)...)
		run("", append(args, "--review", preview.Review, "--yes")...)
	}
	reviewed("transfer", "export", "--workspace", ws, "--repo", catalog.Repositories[0].ID, "--output", file)
	t.Setenv("WARIGARI_DATA_DIR", filepath.Join(base, "other"))
	app = application.New()
	run("", "transfer", "inspect", "--file", file)
	reviewed("transfer", "import", "--file", file)
	dst := filepath.Join(base, "dst")
	if err = os.Mkdir(dst, 0700); err != nil {
		t.Fatal(err)
	}
	run("", "workspace", "attach", "--root", dst, "--workspace", ws, "--yes")
	reviewed("transfer", "restore", "--file", file)
	reviewed("transfer", "resume", "--file", file)
	var report storage.TransferComparison
	raw := run("", "transfer", "compare", "--file", file, "--html", filepath.Join(base, "report.html"))
	if err = json.Unmarshal(raw, &report); err != nil || report.Matched != 1 || report.Placed != 1 || report.RuntimeCount != 1 {
		t.Fatalf("comparison %s %v", raw, err)
	}
}
