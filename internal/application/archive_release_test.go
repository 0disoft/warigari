package application

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
	"time"

	"warigari"
	"warigari/internal/adapters/gitclient"
	"warigari/internal/adapters/updates"
	"warigari/internal/domain"
)

func TestArchiveUpgradeWithReleaseZIPs(t *testing.T) {
	fixtures := os.Getenv("WARIGARI_RELEASE_FIXTURES")
	if fixtures == "" {
		t.Skip("set WARIGARI_RELEASE_FIXTURES to the absolute dist/release directory")
	}
	if !filepath.IsAbs(fixtures) {
		t.Fatal("WARIGARI_RELEASE_FIXTURES must be absolute")
	}
	const previous = "1.3.0"
	next := warigari.Version()
	var platform warigari.ReleaseTarget
	for _, target := range warigari.ReleaseTargets() {
		if target.GoOS == runtime.GOOS && target.GoArch == runtime.GOARCH {
			platform = target
			break
		}
	}
	if platform.OS == "" {
		t.Fatal("no release ZIP for this host")
	}
	const fixtureRemote = "https://github.com/example/archive-fixture.git"
	root := t.TempDir()
	data := filepath.Join(root, "profile")
	seed := filepath.Join(root, "origin")
	reused := filepath.Join(root, "existing")
	empty := filepath.Join(root, "empty")
	for _, folder := range []string{seed, reused, empty} {
		if err := os.Mkdir(folder, 0700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("WARIGARI_DATA_DIR", data)
	t.Setenv("WARIGARI_PACKAGE_LAUNCH", "")
	t.Setenv("GH_CONFIG_DIR", filepath.Join(root, "github-cli"))
	t.Setenv("GH_TOKEN", "")
	t.Setenv("GITHUB_TOKEN", "")
	gitConfigHome := filepath.Join(root, "xdg")
	gitConfig := filepath.Join(gitConfigHome, "git", "config")
	if err := os.MkdirAll(filepath.Dir(gitConfig), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", gitConfigHome)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", gitConfig)
	t.Setenv("GIT_TERMINAL_PROMPT", "0")
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Minute)
	defer cancel()
	git := func(folder string, args ...string) string {
		return strings.TrimSpace(string(runReleaseFixture(t, ctx, folder, "git", args...)))
	}
	git(seed, "config", "--file", gitConfig, "protocol.allow", "never")
	git(seed, "config", "--file", gitConfig, "protocol.file.allow", "always")
	git(seed, "config", "--file", gitConfig, "protocol.https.allow", "never")
	git(seed, "config", "--file", gitConfig, "url."+filepath.ToSlash(seed)+".insteadOf", fixtureRemote)
	resolved, err := gitclient.Execute(ctx, "git", seed, "ls-remote", "--get-url", fixtureRemote)
	if err != nil || filepath.Clean(string(resolved)) != filepath.Clean(seed) {
		t.Fatalf("the isolated Git config does not route to the local fixture: %q, %v", resolved, err)
	}
	git(seed, "init", "--initial-branch=main")
	if err := os.WriteFile(filepath.Join(seed, "README.md"), []byte("matching release fixture\n"), 0600); err != nil {
		t.Fatal(err)
	}
	git(seed, "add", "README.md")
	git(seed, "-c", "user.name=Warigari test", "-c", "user.email=fixture@example.invalid", "commit", "-m", "Initial fixture")
	commit := git(seed, "rev-parse", "HEAD")
	existingCheckout := filepath.Join(reused, "project")
	git(reused, "clone", seed, "project")
	git(existingCheckout, "remote", "set-url", "origin", fixtureRemote)
	localFile := filepath.Join(existingCheckout, "local.txt")
	if err := os.WriteFile(localFile, []byte("preserve untracked work"), 0600); err != nil {
		t.Fatal(err)
	}

	member := "warigari"
	if runtime.GOOS == "windows" {
		member += ".exe"
	}
	target := filepath.Join(root, member)
	oldArchive := readReleaseFixture(t, fixtures, previous, platform.ArchiveName(previous))
	oldZIP, err := zip.NewReader(bytes.NewReader(oldArchive), int64(len(oldArchive)))
	if err != nil {
		t.Fatal(err)
	}
	oldExecutable, err := fs.ReadFile(oldZIP, member)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, oldExecutable, 0700); err != nil {
		t.Fatal(err)
	}
	current, err := updates.InspectExecutable(ctx, target)
	if err != nil || current.Version != previous || !current.ReleaseBuild {
		t.Fatalf("previous archive did not contain the expected release: %+v, %v", current, err)
	}
	command := func(args ...string) json.RawMessage {
		var response struct {
			OK     bool            `json:"ok"`
			Data   json.RawMessage `json:"data"`
			Errors json.RawMessage `json:"errors"`
		}
		raw := runReleaseFixture(t, ctx, root, target, append(args, "--json", "--non-interactive")...)
		if err := json.Unmarshal(raw, &response); err != nil || !response.OK {
			t.Fatalf("%v did not succeed: %s (%v)", args, raw, err)
		}
		return response.Data
	}
	profile := seedReleaseRestoreProfile(t, root, reused, empty, commit, command)
	snapshot := filepath.Join(data, "state.json")
	before, err := os.ReadFile(snapshot)
	if err != nil {
		t.Fatal(err)
	}

	name := platform.ArchiveName(next)
	archive := readReleaseFixture(t, fixtures, next, name)
	goodDigest := fmt.Sprintf("sha256:%x", sha256.Sum256(archive))
	oldDigest := fmt.Sprintf("sha256:%x", sha256.Sum256(oldArchive))
	badDigest := "sha256:" + strings.Repeat("0", 64)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		payload, digest := archive, goodDigest
		switch r.URL.Query().Get("fixture") {
		case "invalid":
			digest = badDigest
		case "wrong-version":
			// The download matches its published size and digest, but the
			// executable inside still reports the previous release.
			payload, digest = oldArchive, oldDigest
		}
		switch r.URL.Path {
		case "/repos/0disoft/warigari/releases":
			_ = json.NewEncoder(w).Encode([]any{map[string]any{
				"tag_name": "v" + next,
				"assets":   []any{map[string]any{"name": name, "state": "uploaded", "size": len(payload), "digest": digest}},
			}})
		case "/0disoft/warigari/releases/download/v" + next + "/" + name:
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()
	app := New()
	transport := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = transport })
	for _, tc := range []struct{ fixture, wantCode string }{
		{"invalid", "SCHEMA_INVALID"},
		{"wrong-version", "SCHEMA_UNSUPPORTED"},
		{"", ""},
	} {
		http.DefaultTransport = releaseFixtureTransport{local: server.URL, wrapped: transport, scenario: tc.fixture}
		status, candidate, err := updates.CheckArchive(ctx, current.Version, current.OS, current.Arch)
		if err != nil || candidate == nil || status.State != "available" {
			t.Fatalf("release selection: %+v, %v", status, err)
		}
		identity, err := archiveTargetIdentity(target)
		if err != nil {
			t.Fatal(err)
		}
		observed := status
		status, err = applyArchiveObservation(status, &next, func() (string, *string, error) {
			backup, err := app.installArchiveUpdate(ctx, candidate, current, target, identity)
			return candidate.Version(), backup, err
		})
		if tc.wantCode != "" {
			var fault *domain.Fault
			if !errors.As(err, &fault) || fault.Code != tc.wantCode {
				t.Fatalf("%s archive: expected %s, got %+v, %v", tc.fixture, tc.wantCode, status, err)
			}
			if !reflect.DeepEqual(status, observed) {
				t.Fatalf("failed verification changed the observed release: before=%+v after=%+v", observed, status)
			}
			assertReleaseFile(t, target, oldExecutable)
			if after, err := archiveTargetIdentity(target); err != nil || !os.SameFile(identity, after) {
				t.Fatalf("%s replaced the installed file: %v", tc.fixture, err)
			}
			entries, err := os.ReadDir(root)
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range entries {
				if strings.HasPrefix(entry.Name(), ".warigari-update-") {
					t.Fatalf("%s left a staged executable: %s", tc.fixture, entry.Name())
				}
			}
		} else if err != nil || status.State != "upgraded" || status.Installed != next || status.BackupID == nil || !status.RestartRequired {
			t.Fatalf("upgrade did not replace the previous binary and save a backup: %+v, %v", status, err)
		}
		assertReleaseFile(t, snapshot, before)
	}
	upgraded, err := updates.InspectExecutable(ctx, target)
	if err != nil || upgraded.Version != next {
		t.Fatalf("installed archive or embedded UI version: %+v, %v", upgraded, err)
	}
	if _, err := os.Stat(filepath.Join(empty, "project")); !os.IsNotExist(err) {
		t.Fatalf("empty target changed before approval: %v", err)
	}
	review := releaseFixtureField(t, command("profile", "review", profile), "review")
	jobID := releaseFixtureField(t, command("profile", "apply", profile, "--review", review, "--yes"), "id")
	command("job", "run", jobID)
	var progress struct {
		Items []struct{ Action, State string } `json:"items"`
	}
	if err := json.Unmarshal(command("profile", "progress", profile), &progress); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, item := range progress.Items {
		got[item.Action] = item.State
	}
	if len(progress.Items) != 2 || got["bind"] != "succeeded" || got["clone"] != "succeeded" {
		t.Fatalf("profile did not bind and clone: %+v", progress)
	}
	assertReleaseFile(t, localFile, []byte("preserve untracked work"))
	for _, folder := range []string{reused, empty} {
		if found := git(filepath.Join(folder, "project"), "rev-parse", "HEAD"); found != commit {
			t.Fatalf("%s restored %s, want %s", folder, found, commit)
		}
	}

	// A missing bound checkout blocks one placement while the first is still reusable.
	// Keep the removed checkout available outside the workspace.
	if err := os.Rename(filepath.Join(empty, "project"), filepath.Join(root, "saved checkout")); err != nil {
		t.Fatal(err)
	}
	review = releaseFixtureField(t, command("profile", "review", profile), "review")
	partial := exec.CommandContext(ctx, target, "profile", "apply", profile, "--review", review,
		"--yes", "--wait", "--json", "--non-interactive")
	partial.Dir = root
	raw, err := partial.Output()
	var exit *exec.ExitError
	var outcome struct {
		Status string `json:"status"`
		Data   struct {
			State string `json:"state"`
		} `json:"data"`
		Errors []Problem `json:"errors"`
	}
	if !errors.As(err, &exit) || exit.ExitCode() != 6 || json.Unmarshal(raw, &outcome) != nil ||
		outcome.Status != "partially-succeeded" || outcome.Data.State != "completed" ||
		len(outcome.Errors) != 1 || outcome.Errors[0].Code != "PARTIAL_FAILURE" {
		t.Fatalf("partial restore was not durably recorded: %s (%v)", raw, err)
	}
	assertReleaseFile(t, localFile, []byte("preserve untracked work"))
}

func seedReleaseRestoreProfile(t *testing.T, root, reused, empty, commit string, command func(...string) json.RawMessage) string {
	t.Helper()
	const source = "src_00000000-0000-4000-8000-000000000001"
	var pins []string
	for index, folder := range []string{reused, empty} {
		workspace := fmt.Sprintf("ws_00000000-0000-4000-8000-%012d", index+1)
		placement := fmt.Sprintf("repo_00000000-0000-4000-8000-%012d", index+1)
		bundle := filepath.Join(root, fmt.Sprintf("layout-%d.json", index))
		raw := fmt.Sprintf(`{
  "format":"warigari.workspace-transfer","schemaVersion":2,
  "catalog":{"format":"warigari.catalog","schemaVersion":2,
    "sources":[{"id":%q,"origin":{"provider":"github","project":"example/archive-fixture"}}],
    "workspaces":[{"id":%q,"name":%q,"scan":{"defaultExclusionsDisabled":[],"ignorePatterns":[]},
      "categories":[],"placements":[{"id":%q,"sourceId":%q,"categoryId":null,"directoryName":"project"}]}]}
}`, source, workspace, filepath.Base(folder), placement, source)
		if err := os.WriteFile(bundle, []byte(raw), 0600); err != nil {
			t.Fatal(err)
		}
		review := releaseFixtureField(t, command("workspace", "import", bundle), "review")
		command("workspace", "import", bundle, "--expect-review", review, "--yes")
		command("workspace", "attach", "--workspace", workspace, "--root", folder, "--yes")
		pins = append(pins, fmt.Sprintf(`{"placementId":%q,"sourceId":%q,"role":"origin","commit":%q}`, placement, source, commit))
	}
	pinsFile := filepath.Join(root, "pins.json")
	if err := os.WriteFile(pinsFile, []byte("["+strings.Join(pins, ",")+"]"), 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"profile", "save", "--name", "Pinned upgrade fixture", "--file", pinsFile}
	review := releaseFixtureField(t, command(args...), "review")
	command(append(args, "--expect-review", review, "--yes")...)
	var rows struct {
		Profiles []struct{ ID string } `json:"profiles"`
	}
	raw := command("profile", "list")
	if err := json.Unmarshal(raw, &rows); err != nil || len(rows.Profiles) != 1 || rows.Profiles[0].ID == "" {
		t.Fatalf("fixture profile was not saved: %s, %v", raw, err)
	}
	return rows.Profiles[0].ID
}

func readReleaseFixture(t *testing.T, directory, version, name string) []byte {
	t.Helper()
	folder := filepath.Join(directory, version)
	raw, err := os.ReadFile(filepath.Join(folder, name))
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := os.ReadFile(filepath.Join(folder, "SHA256SUMS"))
	if err != nil {
		t.Fatal(err)
	}
	expected := fmt.Sprintf("%x  %s", sha256.Sum256(raw), name)
	for _, line := range strings.Split(string(manifest), "\n") {
		if strings.TrimSpace(line) == expected {
			return raw
		}
	}
	t.Fatalf("%s did not match its SHA256SUMS entry", name)
	return nil
}

func runReleaseFixture(t *testing.T, ctx context.Context, folder, executable string, args ...string) []byte {
	t.Helper()
	command := exec.CommandContext(ctx, executable, args...)
	command.Dir = folder
	output, err := command.Output()
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		t.Fatalf("%s %v: %v\n%s%s", filepath.Base(executable), args, err, output, exit.Stderr)
	} else if err != nil {
		t.Fatal(err)
	}
	return output
}

func releaseFixtureField(t *testing.T, raw json.RawMessage, name string) string {
	t.Helper()
	var fields map[string]json.RawMessage
	var value string
	if json.Unmarshal(raw, &fields) != nil || json.Unmarshal(fields[name], &value) != nil || value == "" {
		t.Fatalf("missing %s in %s", name, raw)
	}
	return value
}

func assertReleaseFile(t *testing.T, path string, want []byte) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(raw, want) {
		t.Fatalf("%s changed: %v", path, err)
	}
}

type releaseFixtureTransport struct {
	local    string
	wrapped  http.RoundTripper
	scenario string
}

func (fixture releaseFixtureTransport) RoundTrip(request *http.Request) (*http.Response, error) {
	if request.URL.Host != "api.github.com" && request.URL.Host != "github.com" {
		return nil, fmt.Errorf("unexpected fixture host %q", request.URL.Host)
	}
	base, err := url.Parse(fixture.local)
	if err != nil {
		return nil, err
	}
	proxy := request.Clone(request.Context())
	proxy.URL.Scheme, proxy.URL.Host = base.Scheme, base.Host
	proxy.Host = base.Host
	if fixture.scenario != "" {
		query := proxy.URL.Query()
		query.Set("fixture", fixture.scenario)
		proxy.URL.RawQuery = query.Encode()
	}
	return fixture.wrapped.RoundTrip(proxy)
}
