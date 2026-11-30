package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"warigari/internal/application"
)

func TestJSONResultsAndErrors(t *testing.T) {
	for _, test := range []struct {
		name string
		args []string
		exit int
	}{
		{"version", []string{"version", "--json"}, 0},
		{"version flag", []string{"--version", "--json"}, 0},
		{"help", []string{"--help", "--json"}, 0},
		{"schema", []string{"schema", "--json"}, 0},
		{"unknown", []string{"not-a-command", "--json"}, 2},
		{"upgrade needs confirmation", []string{"upgrade", "--json"}, 3},
		{"flag", []string{"version", "--bogus", "--json"}, 2},
		{"argument", []string{"version", "extra", "--json"}, 2},
		{"port", []string{"ui", "--no-open", "--port=-1", "--json"}, 2},
		{"noninteractive UI", []string{"ui", "--non-interactive", "--json"}, 3},
		{"completion", []string{"completion", "bash", "--json"}, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			code := Execute(context.Background(), test.args, strings.NewReader(""), &out, &errOut, application.New())
			if code != test.exit {
				t.Fatalf("exit %d, expected %d", code, test.exit)
			}
			var result application.Result
			if json.Unmarshal(out.Bytes(), &result) != nil {
				t.Fatal("stdout is not one JSON envelope")
			}
			if result.ExitCode() != test.exit {
				t.Fatal("JSON result and process exit differ")
			}
		})
	}
}

func TestHumanReadableFormattingAndInteractiveWorkspaceResolution(t *testing.T) {
	base := t.TempDir()
	dataDir := filepath.Join(base, "data")
	rootDir := filepath.Join(base, "projects")
	if err := os.MkdirAll(rootDir, 0700); err != nil {
		t.Fatal(err)
	}
	app := application.New()
	var preferredWorkspace string
	app.Env = func(key string) string {
		if key == "WARIGARI_DATA_DIR" {
			return dataDir
		}
		if key == "WARIGARI_WORKSPACE" {
			return preferredWorkspace
		}
		return os.Getenv(key)
	}

	var out, errOut bytes.Buffer
	if code := execute(context.Background(), []string{"version"}, strings.NewReader(""), &out, &errOut, app, true); code != 0 || !strings.HasPrefix(out.String(), "warigari ") {
		t.Fatalf("human version formatting failed: code=%d out=%q err=%q", code, out.String(), errOut.String())
	}

	out.Reset()
	errOut.Reset()
	if code := execute(context.Background(), []string{"doctor"}, strings.NewReader(""), &out, &errOut, app, true); code != 0 || !strings.Contains(out.String(), "Tools & checks:") {
		t.Fatalf("human doctor formatting failed: code=%d out=%q err=%q", code, out.String(), errOut.String())
	}

	// Create a workspace using short flags (-y, -j).
	out.Reset()
	errOut.Reset()
	if code := execute(context.Background(), []string{"workspace", "create", "--name", "Work", "--root", rootDir, "-y", "-j"}, strings.NewReader(""), &out, &errOut, app, true); code != 0 {
		t.Fatalf("workspace create with short flags failed: code=%d out=%q err=%q", code, out.String(), errOut.String())
	}

	// Interactive repo status without --workspace automatically resolves the active workspace!
	out.Reset()
	errOut.Reset()
	if code := execute(context.Background(), []string{"repo", "status"}, strings.NewReader(""), &out, &errOut, app, true); code != 0 || !strings.Contains(out.String(), "No repositories registered") {
		t.Fatalf("interactive default workspace resolution failed: code=%d out=%q err=%q", code, out.String(), errOut.String())
	}

	// Interactive --workspace accepts a human-readable workspace name.
	out.Reset()
	errOut.Reset()
	if code := execute(context.Background(), []string{"repo", "status", "-w", "Work"}, strings.NewReader(""), &out, &errOut, app, true); code != 0 {
		t.Fatalf("interactive workspace name resolution failed: code=%d out=%q err=%q", code, out.String(), errOut.String())
	}

	// Pipes retain script-friendly output and require explicit workspace IDs.
	out.Reset()
	errOut.Reset()
	if code := Execute(context.Background(), []string{"version"}, strings.NewReader(""), &out, &errOut, app); code != 0 || !json.Valid(out.Bytes()) {
		t.Fatalf("redirected version output changed: code=%d out=%q err=%q", code, out.String(), errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if code := Execute(context.Background(), []string{"repo", "status"}, strings.NewReader(""), &out, &errOut, app); code != 2 || !strings.Contains(errOut.String(), "--workspace") {
		t.Fatalf("workspace was inferred for a piped command: code=%d out=%q err=%q", code, out.String(), errOut.String())
	}

	preferredWorkspace = "missing"
	out.Reset()
	errOut.Reset()
	if code := execute(context.Background(), []string{"repo", "status"}, strings.NewReader(""), &out, &errOut, app, true); code == 0 || !strings.Contains(errOut.String(), "RESOURCE_NOT_FOUND") {
		t.Fatalf("invalid environment workspace silently fell back: code=%d out=%q err=%q", code, out.String(), errOut.String())
	}
	out.Reset()
	errOut.Reset()
	if code := execute(context.Background(), []string{"repo", "status", "-w", "Work"}, strings.NewReader(""), &out, &errOut, app, true); code != 0 {
		t.Fatalf("explicit workspace did not override environment: code=%d err=%q", code, errOut.String())
	}

	// Non-interactive JSON mode still strictly requires an explicit workspace ID.
	out.Reset()
	errOut.Reset()
	if code := execute(context.Background(), []string{"repo", "status", "--json"}, strings.NewReader(""), &out, &errOut, app, true); code != 2 || !strings.Contains(out.String(), "--workspace") {
		t.Fatalf("expected explicit workspace error in --json mode: code=%d out=%q", code, out.String())
	}

	// Missing required flag produces an actionable hint naming the flag.
	out.Reset()
	errOut.Reset()
	if code := execute(context.Background(), []string{"workspace", "create", "--json"}, strings.NewReader(""), &out, &errOut, app, true); code != 2 || !strings.Contains(out.String(), "root") {
		t.Fatalf("expected actionable missing --root message: code=%d out=%q", code, out.String())
	}
}
