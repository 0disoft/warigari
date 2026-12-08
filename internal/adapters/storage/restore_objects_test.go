package storage

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"warigari/internal/adapters/gitclient"
	"warigari/internal/domain"
)

const profileFixtureOrigin = "https://github.com/fixture/project.git"
const profileFixtureUpstream = "https://github.com/upstream/project.git"

func TestRestoreProfileSharesOnlyMatchingSourcesAndRoutes(t *testing.T) {
	pin := func(placement, source, role, remote string) RestoreProfileRow {
		return RestoreProfileRow{RestoreProfileEntry: domain.RestoreProfileEntry{PlacementID: placement, SourceID: source, Role: role},
			Origin: "github.com/fixture/project", Remote: remote, Action: "clone"}
	}
	rows := []RestoreProfileRow{
		pin("first", "shared", "origin", "github.com/fixture/project"),
		pin("second", "shared", "origin", "github.com/fixture/project"),
		pin("other-source", "other", "origin", "github.com/fixture/project"),
		pin("other-route", "shared", "upstream", "github.com/upstream/project"),
	}
	pool := newProfileObjectPool(rows)
	if pool == nil || len(pool.groups) != 2 || pool.groups["first"] != pool.groups["second"] {
		t.Fatalf("unexpected clone groups: %+v", pool)
	}
}

func TestRestoreProfileObjectSharingGitSettings(t *testing.T) {
	for _, item := range []struct {
		name, value string
		allowed     bool
	}{
		{"credential.helper", "manager", true},
		{"credential.https://github.com.helper", "!choose-account", false},
		{"credential.https://example.com.helper", "!choose-account", true},
		{"includeif.gitdir:/private/.path", "../config", false},
		{"url.https://example.com.insteadof", "https://github.com/", false},
		{"http.https://github.com.sslcert", "./private.pem", false},
		{"http.sslbackend", "schannel", true},
	} {
		if got := shareableGitSetting(item.name, item.value, []string{profileFixtureOrigin, profileFixtureUpstream}); got != item.allowed {
			t.Errorf("%s: got %v, want %v", item.name, got, item.allowed)
		}
	}
}

func TestRestoreProfileSharedObjects(t *testing.T) {
	fixture := newProfileObjectFixture(t)
	type measurement struct {
		requests  int
		packBytes int64
		elapsed   time.Duration
	}
	results := map[string]measurement{}
	for _, scenario := range []struct{ name, share string }{{"ordinary", "0"}, {"shared", "1"}} {
		t.Setenv("WARIGARI_RESTORE_SHARE_OBJECTS", scenario.share)
		transport := fixture.transport(t)
		store, profile, roots, pins := fixture.device(t, transport, "origin", []string{fixture.first, fixture.second, fixture.second})
		review := reviewProfileClones(t, store, profile)
		started := time.Now()
		run := profileJob(t, store, profile, review.Review)
		elapsed := time.Since(started)
		assertIndependentProfileClones(t, roots, pins, run, transport)
		results[scenario.name] = measurement{transport.clones + transport.fetches, transport.packBytes, elapsed}
	}
	ordinary, shared := results["ordinary"], results["shared"]
	t.Logf("same three placements: ordinary %d requests, %d pack bytes, %s; shared %d requests, %d pack bytes, %s",
		ordinary.requests, ordinary.packBytes, ordinary.elapsed.Round(time.Millisecond),
		shared.requests, shared.packBytes, shared.elapsed.Round(time.Millisecond))
	if ordinary.requests != 3 || shared.requests != 1 || shared.packBytes == 0 || shared.packBytes*2 >= ordinary.packBytes {
		t.Fatalf("expected one remote clone and less than half the transferred pack bytes: %+v", results)
	}
}

func TestRestoreProfileSharedUpstreamPins(t *testing.T) {
	t.Setenv("WARIGARI_RESTORE_SHARE_OBJECTS", "1")
	fixture := newProfileObjectFixture(t)
	transport := fixture.transport(t)
	store, profile, roots, pins := fixture.device(t, transport, "upstream", []string{fixture.upstreamFirst, fixture.upstreamSecond})
	review := reviewProfileClones(t, store, profile)
	run := profileJob(t, store, profile, review.Review)
	assertIndependentProfileClones(t, roots, pins, run, transport)
	want := []string{fixture.upstreamFirst, fixture.upstreamSecond}
	slices.Sort(want)
	if transport.clones != 1 || transport.fetches != 1 || !slices.Equal(transport.fetchedPins, want) {
		t.Fatalf("expected one origin clone and one upstream fetch for both pins, got %d, %d, %v",
			transport.clones, transport.fetches, transport.fetchedPins)
	}
}

func TestRestoreProfileSharedObjectsFallsBack(t *testing.T) {
	t.Setenv("WARIGARI_RESTORE_SHARE_OBJECTS", "1")
	fixture := newProfileObjectFixture(t)
	for _, mode := range []string{"scoped-auth", "fetch-unavailable", "local-copy-unavailable"} {
		t.Run(mode, func(t *testing.T) {
			transport := fixture.transport(t)
			transport.mode = mode
			role, revisions := "origin", []string{fixture.first, fixture.second}
			if mode == "fetch-unavailable" {
				role, revisions = "upstream", []string{fixture.upstreamFirst, fixture.upstreamSecond}
			}
			store, profile, roots, pins := fixture.device(t, transport, role, revisions)
			run := profileJob(t, store, profile, reviewProfileClones(t, store, profile).Review)
			assertIndependentProfileClones(t, roots, pins, run, transport)
			switch mode {
			case "scoped-auth":
				if len(transport.seeds) != 1 || transport.clones != 2 || transport.localCopies != 1 {
					t.Fatalf("the second checkout should use its own authentication: %+v", transport)
				}
			case "fetch-unavailable":
				if transport.clones != 3 || transport.fetches != 3 || transport.localCopies != 0 {
					t.Fatalf("both checkouts should use their ordinary pinned fetches: %+v", transport)
				}
			case "local-copy-unavailable":
				if transport.clones != 3 || transport.localCopies != 2 {
					t.Fatalf("both checkouts should fall back after removing partial scratch work: %+v", transport)
				}
			}
		})
	}
}

func TestRestoreProfileSharedObjectsStopsBeforePublishing(t *testing.T) {
	t.Setenv("WARIGARI_RESTORE_SHARE_OBJECTS", "1")
	fixture := newProfileObjectFixture(t)
	transport := fixture.transport(t)
	store, profile, roots, pins := fixture.device(t, transport, "origin", []string{fixture.first, fixture.second, fixture.first})
	review := reviewProfileClones(t, store, profile)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	transport.stop = cancel
	intent, _ := json.Marshal(map[string]any{"command": "profile.apply", "arguments": map[string]any{"profileId": profile, "review": review.Review}})
	jobID := domain.ID("req")
	if _, err := store.SubmitApprovedJob(ctx, jobID, intent); err != nil {
		t.Fatal(err)
	}
	_, err := store.RunApprovedJob(ctx, jobID, func(ctx context.Context, _ ApprovedJob) (json.RawMessage, error) {
		_, err := store.RunRestoreProfile(ctx, profile, review.Review)
		return nil, err
	})
	requireCode(t, err, "CANCELLED")
	run, err := store.RestoreProfileRun(t.Context(), jobID)
	if err != nil || len(run.Items) != 3 {
		t.Fatalf("recorded cancellation: %+v, %v", run, err)
	}
	succeeded, interrupted, pending := 0, 0, 0
	for _, item := range run.Items {
		path := filepath.Join(roots[item.PlacementID], "project")
		switch item.State {
		case "succeeded":
			succeeded++
			if got := gitFixture(t, path, "rev-parse", "HEAD"); got != pins[item.PlacementID] {
				t.Fatalf("completed checkout HEAD = %s", got)
			}
		case "interrupted":
			interrupted++
			if _, err := os.Stat(path); !os.IsNotExist(err) || item.PlanID == "" {
				t.Fatalf("interrupted checkout appeared at its destination: %+v, %v", item, err)
			}
		case "pending":
			pending++
			if _, err := os.Stat(path); !os.IsNotExist(err) || item.PlanID != "" {
				t.Fatalf("pending checkout acquired a plan or destination: %+v, %v", item, err)
			}
		}
	}
	if succeeded != 1 || interrupted != 1 || pending != 1 {
		details, _ := json.Marshal(run.Items)
		t.Fatalf("expected one completed, one interrupted, and one pending placement: %s", details)
	}
	transport.assertSeedsRemoved(t)
}

type profileObjectFixture struct {
	origin, upstream              string
	first, second                 string
	upstreamFirst, upstreamSecond string
}

func newProfileObjectFixture(t *testing.T) profileObjectFixture {
	t.Helper()
	root := t.TempDir()
	f := profileObjectFixture{origin: filepath.Join(root, "origin.git"), upstream: filepath.Join(root, "upstream.git")}
	for _, remote := range []string{f.origin, f.upstream} {
		gitFixture(t, root, "init", "--bare", "--initial-branch=main", remote)
	}
	checkout := filepath.Join(root, "source")
	gitFixture(t, root, "init", "--initial-branch=main", checkout)
	content := make([]byte, 4<<20)
	if _, err := rand.Read(content); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(checkout, "data.bin"), content, 0600); err != nil {
		t.Fatal(err)
	}
	gitFixture(t, checkout, "add", "data.bin")
	f.first = profileObjectFixtureCommit(t, checkout, "first")
	f.second = profileObjectFixtureCommit(t, checkout, "second")
	gitFixture(t, checkout, "push", f.origin, "HEAD:refs/heads/main")
	f.upstreamFirst = profileObjectFixtureCommit(t, checkout, "upstream first")
	f.upstreamSecond = profileObjectFixtureCommit(t, checkout, "upstream second")
	gitFixture(t, checkout, "push", f.upstream, "HEAD:refs/heads/main")
	return f
}

func profileObjectFixtureCommit(t *testing.T, checkout, message string) string {
	t.Helper()
	gitFixture(t, checkout, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--allow-empty", "-m", message)
	return gitFixture(t, checkout, "rev-parse", "HEAD")
}

func (f profileObjectFixture) device(t *testing.T, remote *profileObjectTransport, role string, revisions []string) (*Store, string, map[string]string, map[string]string) {
	t.Helper()
	ctx := t.Context()
	store, _ := fixtureStore(t)
	store.Git = &gitclient.Client{Run: remote.run}
	source := &domain.RepositorySource{ID: domain.ID("src"),
		Origin:   &domain.ProjectRemote{Provider: "github", Project: "fixture/project"},
		Upstream: &domain.ProjectRemote{Provider: "github", Project: "upstream/project"}}
	entries := make([]domain.RestoreProfileEntry, 0, len(revisions))
	roots, pins := map[string]string{}, map[string]string{}
	for i, revision := range revisions {
		workspace, placement := domain.ID("ws"), domain.ID("repo")
		raw, err := domain.Encode(domain.WorkspaceTransfer{Format: "warigari.workspace-transfer", Version: 2,
			Catalog: domain.Catalog{Format: "warigari.catalog", Version: 2, Workspaces: []domain.Workspace{{
				ID: workspace, Name: fmt.Sprintf("Workspace %d", i+1), Scan: domain.Scan{Disabled: []string{}, Patterns: []string{}},
				Categories: []domain.Category{}, Repositories: []domain.Repository{{ID: placement, DirectoryName: "project", Source: source}},
			}}}})
		if err != nil {
			t.Fatal(err)
		}
		preview, err := store.ImportWorkspace(ctx, raw, "")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.ImportWorkspace(ctx, raw, preview.Review); err != nil {
			t.Fatal(err)
		}
		root := t.TempDir()
		if _, err := store.Execute(ctx, change("workspace.attach", workspace, map[string]any{"root": root})); err != nil {
			t.Fatal(err)
		}
		entries = append(entries, domain.RestoreProfileEntry{PlacementID: placement, SourceID: source.ID, Role: role, Commit: revision})
		roots[placement], pins[placement] = root, revision
	}
	preview, err := store.EditRestoreProfile(ctx, "", "Profile", "", "", entries, false)
	if err != nil {
		t.Fatal(err)
	}
	result, err := store.EditRestoreProfile(ctx, "", "Profile", "", preview.Review, entries, false)
	if err != nil {
		t.Fatal(err)
	}
	return store, result.Profile.ID, roots, pins
}

func reviewProfileClones(t *testing.T, store *Store, profile string) RestoreProfileReview {
	t.Helper()
	review, err := store.ReviewRestoreProfile(t.Context(), profile)
	if err != nil || len(review.Rows) < 2 || slices.ContainsFunc(review.Rows, func(row RestoreProfileRow) bool { return row.Action != "clone" }) {
		t.Fatalf("expected missing placements: %+v, %v", review, err)
	}
	return review
}

func assertIndependentProfileClones(t *testing.T, roots, pins map[string]string, run RestoreProfileRun, transport *profileObjectTransport) {
	t.Helper()
	transport.assertSeedsRemoved(t)
	if len(run.Items) != len(roots) {
		t.Fatalf("incomplete results: %+v", run)
	}
	for _, item := range run.Items {
		if item.State != "succeeded" {
			t.Fatalf("checkout did not succeed: %+v, problem: %+v", item, item.Problem)
		}
		path := filepath.Join(roots[item.PlacementID], "project")
		if gitFixture(t, path, "rev-parse", "HEAD") != pins[item.PlacementID] ||
			gitFixture(t, path, "remote", "get-url", "origin") != profileFixtureOrigin {
			t.Fatalf("wrong pin or origin: %+v", item)
		}
		gitFixture(t, path, "fsck", "--full")
		if _, err := os.Stat(filepath.Join(path, ".git", "objects", "info", "alternates")); !os.IsNotExist(err) {
			t.Fatalf("checkout retains an object alternate: %v", err)
		}
	}
}

type profileObjectTransport struct {
	fixture     profileObjectFixture
	mode        string
	stop        context.CancelFunc
	traceDir    string
	clones      int
	fetches     int
	localCopies int
	packBytes   int64
	fetchedPins []string
	seeds       []string
	firstStage  string
}

func (f profileObjectFixture) transport(t *testing.T) *profileObjectTransport {
	return &profileObjectTransport{fixture: f, traceDir: t.TempDir()}
}

func (p *profileObjectTransport) assertSeedsRemoved(t *testing.T) {
	t.Helper()
	for _, seed := range p.seeds {
		if _, err := os.Stat(seed); !os.IsNotExist(err) {
			t.Fatalf("temporary object source remains: %v", err)
		}
	}
}

func (p *profileObjectTransport) run(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
	args = slices.Clone(args)
	if slices.Contains(args, "--show-scope") && p.mode == "scoped-auth" && !strings.HasPrefix(filepath.Base(dir), "wrgr-objects-") {
		if p.firstStage == "" {
			p.firstStage = dir
		}
		if dir != p.firstStage {
			return []byte("global\x00includeif.gitdir:/second/.path\nscoped-config\x00"), nil
		}
	}
	if slices.Contains(args, "clone") && slices.Contains(args, "--local") {
		p.localCopies++
		if p.stop != nil && p.localCopies == 2 {
			p.stop()
			return nil, domain.Fail("CANCELLED", "The disposable transport was cancelled.")
		}
		if p.mode == "local-copy-unavailable" {
			if err := os.WriteFile(filepath.Join(dir, "partial"), []byte("incomplete scratch"), 0600); err != nil {
				return nil, err
			}
			return nil, domain.Fail("GIT_FAILED", "The disposable local copy failed.")
		}
	}
	trace := ""
	cloneOrigin := false
	for i, arg := range args {
		var local string
		switch arg {
		case profileFixtureOrigin:
			if !slices.Contains(args[:i], "clone") {
				continue
			}
			p.clones++
			cloneOrigin = true
			if slices.Contains(args, "--bare") {
				p.seeds = append(p.seeds, dir)
			}
			local = p.fixture.origin
		case profileFixtureUpstream:
			p.fetches++
			p.fetchedPins = slices.Clone(args[i+1:])
			if p.mode == "fetch-unavailable" && len(p.fetchedPins) > 1 {
				return nil, domain.Fail("GIT_FAILED", "The disposable remote declined a grouped fetch.")
			}
			local = p.fixture.upstream
		default:
			continue
		}
		path := filepath.ToSlash(local)
		if !strings.HasPrefix(path, "/") {
			path = "/" + path
		}
		args[i] = (&url.URL{Scheme: "file", Path: path}).String()
		trace = filepath.Join(p.traceDir, fmt.Sprintf("pack-%d", p.clones+p.fetches))
		break
	}
	out, err := profileFixtureGit(ctx, tool, dir, trace, args...)
	if trace != "" {
		if info, statErr := os.Stat(trace); statErr == nil {
			p.packBytes += info.Size()
		}
	}
	if err == nil && cloneOrigin {
		_, err = profileFixtureGit(ctx, tool, dir, "", "remote", "set-url", "origin", profileFixtureOrigin)
	}
	return out, err
}

func profileFixtureGit(ctx context.Context, tool, dir, trace string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, tool, args...)
	cmd.Dir = dir
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(entry), "GIT_") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	if trace != "" {
		cmd.Env = append(cmd.Env, "GIT_TRACE_PACKFILE="+trace)
	}
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("disposable Git %s: %w", strings.Join(args, " "), err)
	}
	if len(out) > 0 && out[len(out)-1] == 0 {
		return out, nil
	}
	return bytes.TrimSpace(out), nil
}
