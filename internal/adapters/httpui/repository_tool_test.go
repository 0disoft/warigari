package httpui

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
	"time"
)

func TestToolPreferencesEndpointAndPersistence(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "ui-cache")
	cache, err := openSessionCache(directory)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cache.Close() })

	s := fixture(t)
	s.sessionCache = cache

	if request(s, "GET", "/api/v1/tool-preferences", "", "", nil, "").Code != 401 {
		t.Fatal("unauthenticated tool preferences request was accepted")
	}

	cookie, csrf := login(t, s)
	initial := request(s, "GET", "/api/v1/tool-preferences", "", "", cookie, "")
	if initial.Code != 200 {
		t.Fatalf("GET tool-preferences failed: %d %s", initial.Code, initial.Body)
	}
	var payload struct {
		Data ToolPreferencesView `json:"data"`
	}
	if err := json.Unmarshal(initial.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode tool preferences: %v", err)
	}
	if payload.Data.Terminal != "auto" || payload.Data.Editor != "auto" {
		t.Fatalf("unexpected defaults: %+v", payload.Data)
	}
	if len(payload.Data.Terminals) < 2 || len(payload.Data.Editors) < 2 {
		t.Fatalf("expected auto + platform presets, got terminals=%d editors=%d", len(payload.Data.Terminals), len(payload.Data.Editors))
	}

	// Reject unsupported IDs and missing CSRF.
	if request(s, "PUT", "/api/v1/tool-preferences", `{"terminal":"auto","editor":"vscode"}`, testOrigin, cookie, "").Code != 403 {
		t.Fatal("missing CSRF accepted for PUT tool-preferences")
	}
	if request(s, "PUT", "/api/v1/tool-preferences", `{"terminal":"nonexistent-shell"}`, testOrigin, cookie, csrf).Code != 400 {
		t.Fatal("invalid terminal preset was accepted")
	}
	if request(s, "PUT", "/api/v1/tool-preferences", `{"editor":"nonexistent-editor"}`, testOrigin, cookie, csrf).Code != 400 {
		t.Fatal("invalid editor preset was accepted")
	}

	chosenTerminal := payload.Data.Terminals[1].ID
	chosenEditor := payload.Data.Editors[1].ID
	body := `{"terminal":"` + chosenTerminal + `","editor":"` + chosenEditor + `"}`
	updated := request(s, "PUT", "/api/v1/tool-preferences", body, testOrigin, cookie, csrf)
	if updated.Code != 200 {
		t.Fatalf("PUT tool-preferences failed: %d %s", updated.Code, updated.Body)
	}

	// Verify persistence across a new server instance sharing the cache.
	restarted := fixture(t)
	restarted.sessionCache = cache
	after := request(restarted, "GET", "/api/v1/tool-preferences", "", "", cookie, "")
	if after.Code != 200 {
		t.Fatalf("GET after restart failed: %d %s", after.Code, after.Body)
	}
	var persisted struct {
		Data ToolPreferencesView `json:"data"`
	}
	if err := json.Unmarshal(after.Body.Bytes(), &persisted); err != nil {
		t.Fatalf("decode persisted preferences: %v", err)
	}
	if persisted.Data.Terminal != chosenTerminal || persisted.Data.Editor != chosenEditor {
		t.Fatalf("persisted preferences mismatch: got %+v, want terminal=%q editor=%q", persisted.Data, chosenTerminal, chosenEditor)
	}
}

func TestResolveInitialFolder(t *testing.T) {
	base := t.TempDir()
	nested := filepath.Join(base, "sub")
	if err := os.Mkdir(nested, 0700); err != nil {
		t.Fatal(err)
	}
	if got := resolveInitialFolder(nested); got != nested {
		t.Fatalf("existing folder: got %q, want %q", got, nested)
	}
	if got := resolveInitialFolder(filepath.Join(nested, "new-folder")); got != nested {
		t.Fatalf("missing child fallback to parent: got %q, want %q", got, nested)
	}
	if got := resolveInitialFolder("relative/path"); got != "" {
		t.Fatalf("relative path should return empty, got %q", got)
	}
	if got := resolveInitialFolder(""); got != "" {
		t.Fatalf("empty path should return empty, got %q", got)
	}
}

func TestSupportedToolPreferencesByPlatform(t *testing.T) {
	if !isSupportedToolPreference(runtime.GOOS, "terminal", "auto") || !isSupportedToolPreference(runtime.GOOS, "editor", "auto") {
		t.Fatal("auto must always be supported")
	}
	if !isSupportedToolPreference("windows", "terminal", "wt") || !isSupportedToolPreference("windows", "terminal", "pwsh") {
		t.Fatal("windows modern terminals must be supported")
	}
	if !isSupportedToolPreference("windows", "editor", "cursor") || !isSupportedToolPreference("windows", "editor", "antigravity") {
		t.Fatal("modern editors must be supported on windows")
	}
	if isSupportedToolPreference("windows", "editor", "rm -rf /") {
		t.Fatal("arbitrary command string must not be supported")
	}
}

func TestPreparedLauncher(t *testing.T) {
	if file := os.Getenv("WARIGARI_TEST_PREPARED_CHILD"); file != "" {
		if !slices.Contains(os.Args, "--new-window") || os.Getenv("PATH") != "test-child-path" {
			t.Fatal("wrong child environment")
		}
		if err := os.WriteFile(file, []byte("started"), 0600); err != nil {
			t.Fatal(err)
		}
		return
	}
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "started")
	cmd := exec.Command(binary, "-test.run=^TestPreparedLauncher$", "--", "--reuse-window")
	parent := os.Getenv("PATH")
	_, err = startPreparedTool(t.Context(), cmd, []string{"PATH=test-child-path", "WARIGARI_TEST_PREPARED_CHILD=" + file, "SystemRoot=" + os.Getenv("SystemRoot")})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for {
		if data, err := os.ReadFile(file); err == nil && string(data) == "started" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("prepared process did not receive its PATH")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if os.Getenv("PATH") != parent {
		t.Fatal("changed parent PATH")
	}
}
