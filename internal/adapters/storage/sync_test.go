package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
	"warigari/internal/adapters/gitclient"
	"warigari/internal/domain"
)

type syncFixture struct {
	Catalog    string
	Project    string
	Public     bool
	Pushes     int
	BeforePush func()
	FailClone  bool
}

func (f *syncFixture) client(t *testing.T) *gitclient.Client {
	t.Helper()
	return &gitclient.Client{Run: func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		if tool == "gh" {
			switch {
			case strings.HasPrefix(joined, "auth status"):
				return []byte(`{"hosts":{"github.com":[{"login":"developer","active":true,"state":"success","tokenSource":"keyring"}]}}`), nil
			case strings.HasPrefix(joined, "auth switch"):
				return nil, nil
			case strings.HasPrefix(joined, "repo view"):
				raw, _ := json.Marshal(gitclient.RemoteRepository{Name: "developer/catalog", Private: !f.Public, Permission: "ADMIN"})
				return raw, nil
			}
			return nil, domain.Fail("ACCESS_DENIED", "Unexpected fixture API request.")
		}
		copyArgs := append([]string{}, args...)
		clone := false
		push := false
		for i, a := range copyArgs {
			if a == "clone" {
				clone = true
			}
			if a == "push" {
				push = true
			}
			if a == "https://github.com/developer/catalog.git" {
				copyArgs[i] = f.Catalog
			}
			if a == "https://github.com/developer/project.git" {
				copyArgs[i] = f.Project
			}
		}
		if push {
			f.Pushes++
			if f.BeforePush != nil {
				fn := f.BeforePush
				f.BeforePush = nil
				fn()
			}
		}
		if clone && f.FailClone {
			return nil, domain.Fail("NETWORK_FAILED", "Disposable clone failed.")
		}
		out, e := gitclient.Execute(ctx, tool, dir, copyArgs...)
		if clone && e == nil {
			gitFixture(t, dir, "remote", "set-url", "origin", "https://github.com/developer/project.git")
		}
		return out, e
	}}
}
func syncDevice(t *testing.T, f *syncFixture) (*Store, string) {
	t.Helper()
	s, root := fixtureStore(t)
	s.Git = f.client(t)
	if _, e := s.GitHub(context.Background(), "auth.select", map[string]any{"account": "developer"}, true); e != nil {
		t.Fatal(e)
	}
	return s, root
}
func syncChange(t *testing.T, s *Store, command string, args map[string]any) SyncOperation {
	t.Helper()
	c := change(command, "", args)
	p, e := s.SyncPrepare(context.Background(), c, true)
	if e != nil {
		t.Fatal("sync prepare", command, e)
	}
	if p.State != "ready" {
		t.Fatal("unexpected conflicts", p.Conflicts)
	}
	op, e := s.SyncApply(context.Background(), p, domain.ID("req"), domain.Hash(command+domain.ID("req")))
	if e != nil || op.State != "succeeded" {
		t.Fatal("sync apply", command, e, op.State, op.Error)
	}
	return op
}
func connectSync(t *testing.T, s *Store) {
	syncChange(t, s, "sync.connect", map[string]any{"repository": map[string]any{"host": "github.com", "owner": "developer", "name": "catalog"}})
}
func syncRemotes(t *testing.T) *syncFixture {
	t.Helper()
	directory := t.TempDir()
	f := &syncFixture{Catalog: filepath.Join(directory, "catalog.git"), Project: filepath.Join(directory, "project.git")}
	gitFixture(t, directory, "init", "--bare", "--initial-branch=main", f.Catalog)
	gitFixture(t, directory, "init", "--bare", "--initial-branch=main", f.Project)
	seed := filepath.Join(directory, "seed")
	gitFixture(t, directory, "clone", f.Project, seed)
	gitFixture(t, seed, "config", "user.name", "Fixture")
	gitFixture(t, seed, "config", "user.email", "fixture@example.invalid")
	_ = os.WriteFile(filepath.Join(seed, "committed.txt"), []byte("tracked"), 0600)
	gitFixture(t, seed, "add", ".")
	gitFixture(t, seed, "commit", "-m", "initial")
	gitFixture(t, seed, "push", "-u", "origin", "main")
	return f
}
func sourceCatalog(t *testing.T, s *Store, root string, f *syncFixture) (string, string, string) {
	t.Helper()
	ctx := context.Background()
	r, e := s.Execute(ctx, change("workspace.create", "", map[string]any{"name": "Default", "root": root}))
	if e != nil {
		t.Fatal(e)
	}
	ws := r.WorkspaceID
	category := addCategory(t, s, ws, "Work", nil)
	gitFixture(t, root, "clone", f.Project, "project")
	gitFixture(t, filepath.Join(root, "project"), "remote", "set-url", "origin", "https://github.com/developer/project.git")
	_, e = s.Execute(ctx, change("repo.add", ws, map[string]any{"relativePath": "project", "categoryId": category}))
	if e != nil {
		t.Fatal(e)
	}
	view, _ := s.Load(ctx)
	w, _ := view.Snapshot.Find(ws)
	repo := w.Repositories[0].ID
	_ = os.WriteFile(filepath.Join(root, "Work", "project", "local.txt"), []byte("A-only uncommitted"), 0600)
	return ws, category, repo
}
func TestTwoDevicesCatalogPlacementCloneMoveAndOrphanQuarantine(t *testing.T) {
	f := syncRemotes(t)
	a, aroot := syncDevice(t, f)
	b, broot := syncDevice(t, f)
	ws, category, repo := sourceCatalog(t, a, aroot, f)
	connectSync(t, a)
	syncChange(t, a, "sync.upload", map[string]any{})
	connectSync(t, b)
	syncChange(t, b, "sync.download", map[string]any{})
	ctx := context.Background()
	bv, e := b.Load(ctx)
	if e != nil {
		t.Fatal(e)
	}
	_, bl := bv.Snapshot.Find(ws)
	if bl != nil {
		t.Fatal("download invented a device root")
	}
	status, e := b.SyncStatus(ctx)
	if e != nil {
		t.Fatal(e)
	}
	if rows := status["unconfiguredWorkspaces"].([]domain.Workspace); len(rows) != 1 || rows[0].ID != ws {
		t.Fatal("status did not list the downloaded workspace without a root")
	}
	if _, e = b.Execute(ctx, change("workspace.attach", ws, map[string]any{"root": broot})); e != nil {
		t.Fatal(e)
	}
	status, e = b.SyncStatus(ctx)
	if e != nil {
		t.Fatal(e)
	}
	pending := status["pendingPlacements"].([]any)
	if len(pending) != 2 || pending[0].(map[string]any)["entityId"] != category ||
		pending[1].(map[string]any)["entityId"] != repo || pending[1].(map[string]any)["hasBinding"] != false {
		t.Fatalf("unexpected pending placements after attaching a root: %+v", pending)
	}
	if _, e = b.Execute(ctx, change("category.place", ws, map[string]any{"categoryId": category})); e != nil {
		t.Fatal(e)
	}
	p, e := b.GitPrepare(ctx, change("repo.clone", ws, map[string]any{"repositoryIds": []string{repo}}), true)
	if e != nil {
		t.Fatal(e)
	}
	batch, e := b.GitApply(ctx, p, domain.ID("req"), domain.Hash("clone"))
	if e != nil || batch.State != "succeeded" {
		reportCloneFailure(t, batch)
		t.Fatal(batch.State, batch.Items, e)
	}
	status, e = b.SyncStatus(ctx)
	if e != nil || len(status["pendingPlacements"].([]any)) != 0 {
		t.Fatalf("verified placements were still pending: %v", e)
	}
	if _, e = os.Stat(filepath.Join(broot, "Work", "project", "local.txt")); !os.IsNotExist(e) {
		t.Fatal("uncommitted files crossed devices")
	}
	_ = os.WriteFile(filepath.Join(broot, "Work", "project", "local.txt"), []byte("B-only"), 0600)
	if _, e = a.Execute(ctx, change("category.rename", ws, map[string]any{"categoryId": category, "name": "Clients"})); e != nil {
		t.Fatal(e)
	}
	syncChange(t, a, "sync.upload", map[string]any{})
	syncChange(t, b, "sync.download", map[string]any{})
	if _, e = os.Stat(filepath.Join(broot, "Work")); e != nil {
		t.Fatal("download moved files without placement confirmation")
	}
	_ = os.Mkdir(filepath.Join(broot, "Clients"), 0700)
	_ = os.WriteFile(filepath.Join(broot, "Clients", "occupied"), []byte("keep"), 0600)
	blocked, e := b.Prepare(ctx, change("category.place", ws, map[string]any{"categoryId": category}), true)
	if e != nil || blocked.Plan.State != "blocked" {
		t.Fatal(blocked.Plan.State, e)
	}
	if raw, _ := os.ReadFile(filepath.Join(broot, "Clients", "occupied")); string(raw) != "keep" {
		t.Fatal("occupied target was overwritten")
	}
	_ = os.RemoveAll(filepath.Join(broot, "Clients"))
	if _, e = b.Execute(ctx, change("category.place", ws, map[string]any{"categoryId": category})); e != nil {
		t.Fatal(e)
	}
	if raw, _ := os.ReadFile(filepath.Join(broot, "Clients", "project", "local.txt")); string(raw) != "B-only" {
		t.Fatal("local work lost during reconciliation")
	}
	if _, e = a.Execute(ctx, change("repo.remove", ws, map[string]any{"repositoryId": repo, "removalPolicy": "keep-files"})); e != nil {
		t.Fatal(e)
	}
	syncChange(t, a, "sync.upload", map[string]any{})
	syncChange(t, b, "sync.download", map[string]any{})
	bv, e = b.Load(ctx)
	if e != nil {
		t.Fatal(e)
	}
	_, bl = bv.Snapshot.Find(ws)
	if binding(bl, repo) == nil || !binding(bl, repo).Orphaned {
		t.Fatal("remote removal lost the actual binding")
	}
	if _, e = os.Stat(filepath.Join(broot, "Clients", "project", "local.txt")); e != nil {
		t.Fatal("remote deletion touched local data")
	}
	receipt, e := b.Execute(ctx, change("orphan.remove", ws, map[string]any{"entityId": repo, "removalPolicy": "quarantine", "acknowledgeRisk": true}))
	if e != nil {
		t.Fatal("orphan quarantine", e)
	}
	if _, e = b.Execute(ctx, change("trash.restore", ws, map[string]any{"operationId": receipt.OperationID, "entityId": repo})); e != nil {
		t.Fatal("orphan restore", e)
	}
	if raw, _ := os.ReadFile(filepath.Join(broot, "Clients", "project", "local.txt")); string(raw) != "B-only" {
		t.Fatal("orphan restore lost local files")
	}
}
func TestAcceptPlacementsDistinguishesMissingAndLocalOnlyRepositories(t *testing.T) {
	remote := domain.GitHub{Host: "github.com", Owner: "fixture", Name: "project"}
	same := remote
	for _, tc := range []struct {
		name          string
		before, after *domain.GitHub
		hadRepository bool
		applied       bool
	}{
		{"local-only", nil, nil, true, true},
		{"new local-only identity", nil, nil, false, false},
		{"remote added", nil, &remote, true, false},
		{"remote removed", &remote, nil, true, false},
		{"equal remotes at different addresses", &remote, &same, true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id, repo := domain.ID("ws"), domain.ID("repo")
			before := domain.Catalog{Workspaces: []domain.Workspace{{ID: id}}}
			if tc.hadRepository {
				before.Workspaces[0].Repositories = []domain.Repository{{ID: repo, DirectoryName: "project", GitHub: tc.before}}
			}
			oldRevision := domain.Hash(before)
			target := domain.Snapshot{
				Catalog: domain.Catalog{Workspaces: []domain.Workspace{{
					ID: id, Repositories: []domain.Repository{{ID: repo, DirectoryName: "project", GitHub: tc.after}},
				}}},
				Local: domain.LocalState{Workspaces: []domain.LocalWorkspace{{
					WorkspaceID: id, Bindings: []domain.Binding{{
						EntityID: repo, Kind: "repository", ActualPath: "project",
						Orphaned: !tc.hadRepository, AppliedRevision: &oldRevision,
					}},
				}}},
			}
			(&Store{}).acceptPlacements(&target, before)
			local := target.Local.Workspaces[0]
			binding := local.Bindings[0]
			if binding.Orphaned || (binding.AppliedRevision != nil) != tc.applied ||
				(binding.AppliedRevision != nil && *binding.AppliedRevision != *local.TargetRevision) {
				t.Fatalf("unexpected repository placement: orphaned=%t applied=%t", binding.Orphaned, binding.AppliedRevision != nil)
			}
		})
	}
}

func TestUnrelatedFileEditPreservesPendingRepositoryIdentity(t *testing.T) {
	ctx := context.Background()
	f := syncRemotes(t)
	s, root := syncDevice(t, f)
	workspace, _, repo := sourceCatalog(t, s, root, f)
	unrelated := addCategory(t, s, workspace, "Unrelated", nil)
	connectSync(t, s)
	syncChange(t, s, "sync.upload", map[string]any{})

	seed := filepath.Join(t.TempDir(), "seed")
	gitFixture(t, filepath.Dir(seed), "clone", f.Catalog, seed)
	gitFixture(t, seed, "config", "user.name", "Fixture")
	gitFixture(t, seed, "config", "user.email", "fixture@example.invalid")
	catalogPath := filepath.Join(seed, "catalog.json")
	raw, err := os.ReadFile(catalogPath)
	if err != nil {
		t.Fatal(err)
	}
	var catalog domain.Catalog
	if err := json.Unmarshal(raw, &catalog); err != nil {
		t.Fatal(err)
	}
	catalog.Workspaces[0].Repositories[0].GitHub.Name = "replacement"
	raw, err = domain.Encode(catalog.Canonical())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(catalogPath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	gitFixture(t, seed, "add", "catalog.json")
	gitFixture(t, seed, "commit", "-m", "Change repository identity")
	gitFixture(t, seed, "push")
	syncChange(t, s, "sync.download", map[string]any{})

	pending := func() bool {
		t.Helper()
		status, err := s.SyncStatus(ctx)
		if err != nil {
			t.Fatal(err)
		}
		for _, row := range status["pendingPlacements"].([]any) {
			if row.(map[string]any)["entityId"] == repo {
				return true
			}
		}
		return false
	}
	if !pending() {
		t.Fatal("catalog download hid the repository identity change")
	}
	edit := change("category.rename", workspace, map[string]any{"categoryId": unrelated, "name": "Renamed"})
	plan, err := s.Prepare(ctx, edit, true)
	if err != nil || plan.Plan.State != "ready" {
		t.Fatalf("unrelated rename was not ready: %v", err)
	}
	if _, err := s.Apply(ctx, plan.Plan.ID, domain.ID("req"), domain.Hash("unrelated rename")); err != nil {
		t.Fatal(err)
	}
	if !pending() {
		t.Fatal("unrelated rename cleared the pending repository identity")
	}
	_, draft := plan.Draft.Find(workspace)
	if binding(draft, repo).AppliedRevision != nil {
		t.Fatal("unrelated rename preview claimed the repository as applied")
	}

	project := filepath.Join(root, "Work", "project")
	gitFixture(t, project, "remote", "set-url", "origin", "https://github.com/developer/replacement.git")
	if _, err := s.Execute(ctx, change("repo.place", workspace, map[string]any{"repositoryId": repo})); err != nil {
		t.Fatal(err)
	}
	if pending() {
		t.Fatal("explicit validation of the new identity left the repository pending")
	}
}

func TestSyncLostPushResponseReconcilesWithoutAnotherPush(t *testing.T) {
	f := syncRemotes(t)
	s, root := syncDevice(t, f)
	sourceCatalog(t, s, root, f)
	connectSync(t, s)
	p, e := s.SyncPrepare(context.Background(), change("sync.upload", "", map[string]any{}), true)
	if e != nil {
		t.Fatal(e)
	}
	s.Fault = func(point string) error {
		if point == "after-sync-push" {
			return errors.New("lost reply")
		}
		return nil
	}
	op, e := s.SyncApply(context.Background(), p, domain.ID("req"), domain.Hash("lost"))
	if e != nil || op.State != "interrupted" {
		t.Fatal(op.State, e)
	}
	upgradeAttempted := false
	e = s.WithUpgrade(context.Background(), func(*string) error {
		upgradeAttempted = true
		return nil
	})
	var locked *OperationError
	if upgradeAttempted || !errors.As(e, &locked) || locked.Fault.Code != "STATE_LOCKED" || locked.OperationID != op.ID {
		t.Fatalf("upgrade did not report the interrupted sync operation: %v", e)
	}
	s.Fault = nil
	pushes := f.Pushes
	result, e := s.SyncOperations(context.Background(), op.ID, "resume")
	if e != nil || len(result) != 1 || !result[0].Accepted || f.Pushes != pushes {
		t.Fatal("replay or failed recovery", result, e, f.Pushes, pushes)
	}
}
func TestSyncPlanReplayOnlyReturnsRecordedUpload(t *testing.T) {
	for _, tc := range []struct {
		point  string
		pushes int
		state  string
	}{
		{"before-sync-push", 0, "interrupted"},
		{"after-sync-push", 1, "succeeded"},
	} {
		t.Run(tc.point, func(t *testing.T) {
			ctx := context.Background()
			f := syncRemotes(t)
			s, root := syncDevice(t, f)
			sourceCatalog(t, s, root, f)
			connectSync(t, s)
			p, err := s.SyncPrepare(ctx, change("sync.upload", "", map[string]any{}), true)
			if err != nil {
				t.Fatal(err)
			}
			s.Fault = func(stage string) error {
				if stage == tc.point {
					return errors.New("simulated interruption")
				}
				return nil
			}
			request, digest := domain.ID("req"), domain.Hash(tc.point)
			op, err := s.SyncApply(ctx, p, request, digest)
			if err != nil || op.Commit == "" || op.Accepted || f.Pushes != tc.pushes {
				t.Fatalf("unexpected checkpoint: state=%s accepted=%t pushes=%d err=%v", op.State, op.Accepted, f.Pushes, err)
			}
			s.Fault = nil
			// Restore the journal as it stood before the worker could save its final error.
			op, err = s.syncUpdate(ctx, op.ID, func(v *SyncOperation) error {
				v.State = "running"
				v.Error = nil
				v.Finished = nil
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			before, err := s.Load(ctx)
			if err != nil {
				t.Fatal(err)
			}

			run := s.Git.Run
			calls := 0
			s.Git.Run = func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
				calls++
				return run(ctx, tool, dir, args...)
			}
			for _, id := range []string{request, domain.ID("req")} {
				replayed, err := s.SyncApply(ctx, p, id, digest)
				if err != nil || domain.Hash(replayed) != domain.Hash(op) || calls != 0 {
					t.Fatalf("plan replay changed the recorded outcome: state=%s accepted=%t toolCalls=%d err=%v", replayed.State, replayed.Accepted, calls, err)
				}
			}
			after, err := s.Load(ctx)
			if err != nil || *after.Digest != *before.Digest {
				t.Fatal("plan replay changed the accepted snapshot", err)
			}

			resumed, err := s.SyncOperations(ctx, op.ID, "resume")
			if err != nil || len(resumed) != 1 || resumed[0].State != tc.state ||
				resumed[0].Accepted != (tc.pushes == 1) || f.Pushes != tc.pushes {
				t.Fatalf("recovery must verify the commit without pushing: result=%v pushes=%d err=%v", resumed, f.Pushes, err)
			}
		})
	}
}

func TestSyncConflictsResolutionAndLocalBaseline(t *testing.T) {
	f := syncRemotes(t)
	a, aroot := syncDevice(t, f)
	b, _ := syncDevice(t, f)
	ws, cat, _ := sourceCatalog(t, a, aroot, f)
	connectSync(t, a)
	syncChange(t, a, "sync.upload", map[string]any{})
	connectSync(t, b)
	syncChange(t, b, "sync.download", map[string]any{})
	ctx := context.Background()
	// Independent portable fields merge without moving any physical folders.
	edit := func(s *Store, name string) {
		t.Helper()
		e := s.locked(ctx, true, func(root *os.Root) error {
			v, e := s.load(root, true)
			if e != nil {
				return e
			}
			target := domain.Clone(v.Snapshot)
			w, _ := target.Find(ws)
			w.Name = name
			return s.commit(root, v, target)
		})
		if e != nil {
			t.Fatal(e)
		}
	}
	edit(a, "Alpha")
	edit(b, "Beta")
	syncChange(t, a, "sync.upload", map[string]any{})
	p, e := b.SyncPrepare(ctx, change("sync.download", "", map[string]any{}), true)
	if e != nil || p.State != "blocked" || len(p.Conflicts) != 1 {
		t.Fatal(p.Conflicts, e)
	}
	if _, e = b.SyncApply(ctx, p, domain.ID("req"), domain.Hash("blocked")); e == nil {
		t.Fatal("unresolved sync accepted")
	}
	resolved, e := b.SyncResolve(ctx, p.ID, domain.ID("req"), domain.Hash("resolution"), []map[string]any{{"conflictId": p.Conflicts[0].ID, "choice": "use-remote"}}, true)
	if e != nil {
		t.Fatal(e)
	}
	op, e := b.SyncApply(ctx, resolved, domain.ID("req"), domain.Hash("resolve-apply"))
	if e != nil || !op.Accepted {
		t.Fatal(op, e)
	}
	v, _ := b.Load(ctx)
	w, _ := v.Snapshot.Find(ws)
	if w.Name != "Alpha" || w.Categories[0].ID != cat {
		t.Fatal("resolution changed stable identities")
	}
	// Local-only edits survive a download and remain a delta against the remote baseline.
	edit(b, "Local pending")
	syncChange(t, b, "sync.download", map[string]any{})
	v, _ = b.Load(ctx)
	w, _ = v.Snapshot.Find(ws)
	if w.Name != "Local pending" || v.Snapshot.SyncBase.Workspaces[0].Name != "Alpha" {
		t.Fatal("download incorrectly acknowledged unpublished local changes")
	}
}
func TestSyncPreservesUnrelatedFilesRejectsRacesAndUnsupportedCatalog(t *testing.T) {
	f := syncRemotes(t)
	seed := filepath.Join(t.TempDir(), "seed")
	gitFixture(t, filepath.Dir(seed), "clone", f.Catalog, seed)
	gitFixture(t, seed, "config", "user.name", "Fixture")
	gitFixture(t, seed, "config", "user.email", "fixture@example.invalid")
	_ = os.WriteFile(filepath.Join(seed, "README.md"), []byte("unrelated content"), 0600)
	_ = os.WriteFile(filepath.Join(seed, ".gitattributes"), []byte("catalog.json filter=not-installed\n"), 0600)
	gitFixture(t, seed, "add", ".")
	gitFixture(t, seed, "commit", "-m", "unrelated")
	gitFixture(t, seed, "push", "-u", "origin", "main")
	initial := gitFixture(t, seed, "rev-parse", "HEAD")
	s, root := syncDevice(t, f)
	sourceCatalog(t, s, root, f)
	connectSync(t, s)
	syncChange(t, s, "sync.upload", map[string]any{})
	changed := gitFixture(t, seed, "--git-dir="+f.Catalog, "diff-tree", "--no-commit-id", "--name-only", "-r", initial, "refs/heads/main")
	if changed != "catalog.json" {
		t.Fatal("unrelated paths changed", changed)
	}
	if data := gitFixture(t, seed, "--git-dir="+f.Catalog, "show", "refs/heads/main:README.md"); data != "unrelated content" {
		t.Fatal(data)
	}
	p, e := s.SyncPrepare(context.Background(), change("sync.upload", "", map[string]any{}), true)
	if e != nil {
		t.Fatal(e)
	}
	before, _ := os.ReadFile(filepath.Join(s.Directory, "state.json"))
	f.BeforePush = func() {
		gitFixture(t, seed, "pull", "--ff-only")
		_ = os.WriteFile(filepath.Join(seed, "README.md"), []byte("concurrent change"), 0600)
		gitFixture(t, seed, "add", "README.md")
		gitFixture(t, seed, "commit", "-m", "concurrent")
		gitFixture(t, seed, "push")
	}
	op, e := s.SyncApply(context.Background(), p, domain.ID("req"), domain.Hash("racing"))
	if e != nil || op.State != "failed" || op.Error == nil || op.Error.Code != "PLAN_STALE" {
		t.Fatal(op.State, op.Error, e)
	}
	after, _ := os.ReadFile(filepath.Join(s.Directory, "state.json"))
	if string(before) != string(after) {
		t.Fatal("rejected push accepted metadata")
	}
	gitFixture(t, seed, "pull", "--ff-only")
	raw := []byte(`{"format":"warigari.catalog","schemaVersion":999,"future":true}`)
	_ = os.WriteFile(filepath.Join(seed, "catalog.json"), raw, 0600)
	gitFixture(t, seed, "add", "catalog.json")
	gitFixture(t, seed, "commit", "-m", "future schema")
	gitFixture(t, seed, "push")
	_, e = s.SyncPrepare(context.Background(), change("sync.download", "", map[string]any{}), true)
	if e == nil {
		t.Fatal("unsupported remote catalog was normalized")
	}
	after, _ = os.ReadFile(filepath.Join(s.Directory, "state.json"))
	if string(before) != string(after) {
		t.Fatal("unsupported catalog modified local state")
	}
	if gitFixture(t, seed, "--git-dir="+f.Catalog, "show", "refs/heads/main:catalog.json") != string(raw) {
		t.Fatal("unsupported remote bytes were replaced")
	}
}
func TestRemoteWorkspaceDeletionKeepsRootsAndOrphanUnlinkPreservesFiles(t *testing.T) {
	f := syncRemotes(t)
	a, aroot := syncDevice(t, f)
	b, broot := syncDevice(t, f)
	ws, cat, _ := sourceCatalog(t, a, aroot, f)
	connectSync(t, a)
	syncChange(t, a, "sync.upload", map[string]any{})
	connectSync(t, b)
	syncChange(t, b, "sync.download", map[string]any{})
	ctx := context.Background()
	if _, e := b.Execute(ctx, change("workspace.attach", ws, map[string]any{"root": broot})); e != nil {
		t.Fatal(e)
	}
	if _, e := b.Execute(ctx, change("category.place", ws, map[string]any{"categoryId": cat})); e != nil {
		t.Fatal(e)
	}
	_ = os.WriteFile(filepath.Join(broot, "Work", "personal"), []byte("keep"), 0600)
	if _, e := a.Execute(ctx, change("workspace.remove", ws, map[string]any{"removalPolicy": "keep-files"})); e != nil {
		t.Fatal(e)
	}
	syncChange(t, a, "sync.upload", map[string]any{})
	syncChange(t, b, "sync.download", map[string]any{})
	v, _ := b.Load(ctx)
	w, local := v.Snapshot.Find(ws)
	if w != nil || local == nil || !binding(local, cat).Orphaned {
		t.Fatal("removed workspace was not retained locally")
	}
	if _, e := b.Execute(ctx, change("orphan.remove", ws, map[string]any{"entityId": cat, "removalPolicy": "keep-files"})); e != nil {
		t.Fatal(e)
	}
	if data, e := os.ReadFile(filepath.Join(broot, "Work", "personal")); e != nil || string(data) != "keep" {
		t.Fatal("local orphan decision deleted files", e)
	}
	if _, e := os.Stat(broot); e != nil {
		t.Fatal("workspace root disappeared")
	}
}
func TestSyncRequiresPrivateRepository(t *testing.T) {
	f := syncRemotes(t)
	f.Public = true
	s, _ := syncDevice(t, f)
	_, e := s.SyncPrepare(context.Background(), change("sync.connect", "", map[string]any{"repository": map[string]any{"host": "github.com", "owner": "developer", "name": "catalog"}}), true)
	requireCode(t, e, "SYNC_NOT_PRIVATE")
}

func TestCatalogLargerThanCommandOutputLimitSyncs(t *testing.T) {
	ctx := context.Background()
	f := syncRemotes(t)
	source, root := syncDevice(t, f)
	receiver, _ := syncDevice(t, f)
	connectSync(t, source)
	connectSync(t, receiver)
	receipt, err := source.Execute(ctx, change("workspace.create", "", map[string]any{"name": "Large catalog", "root": root}))
	if err != nil {
		t.Fatal(err)
	}
	var expected string
	err = source.locked(ctx, true, func(root *os.Root) error {
		base, err := source.load(root, true)
		if err != nil {
			return err
		}
		target := domain.Clone(base.Snapshot)
		workspace, _ := target.Find(receipt.WorkspaceID)
		for i := range 3400 {
			workspace.Repositories = append(workspace.Repositories, domain.Repository{
				ID: domain.ID("repo"), DirectoryName: fmt.Sprintf("repo-%04d-%s", i, strings.Repeat("x", 100)),
				Description: strings.Repeat("x", 160),
			})
		}
		raw, err := domain.Encode(target.Catalog.Canonical())
		if err != nil {
			return err
		}
		if len(raw) <= 1<<20 {
			t.Fatalf("catalog did not exceed the normal Git output limit: %d bytes", len(raw))
		}
		expected = domain.Hash(target.Catalog.Canonical())
		return source.commit(root, base, target)
	})
	if err != nil {
		t.Fatal(err)
	}
	upload := syncChange(t, source, "sync.upload", map[string]any{})
	syncChange(t, receiver, "sync.download", map[string]any{})
	received, err := receiver.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if domain.Hash(received.Snapshot.Catalog.Canonical()) != expected || received.Snapshot.Local.Sync.RemoteRevision == nil ||
		*received.Snapshot.Local.Sync.RemoteRevision != "git:"+upload.Commit || f.Pushes != 1 {
		t.Fatal("large catalog transfer did not preserve the catalog and its accepted remote commit")
	}
}
func TestDownloadedSelectiveClonesKeepPartialOutcomesAndRetrySelection(t *testing.T) {
	f := syncRemotes(t)
	a, aroot := syncDevice(t, f)
	b, broot := syncDevice(t, f)
	ws, cat, repo := sourceCatalog(t, a, aroot, f)
	ctx := context.Background()
	p, e := a.GitPrepare(ctx, change("repo.clone", ws, map[string]any{"github": "developer/project", "directoryName": "mirror", "categoryId": cat}), true)
	if e != nil {
		t.Fatal(e)
	}
	cloned, e := a.GitApply(ctx, p, domain.ID("req"), domain.Hash("second-clone"))
	if e != nil || cloned.State != "succeeded" {
		reportCloneFailure(t, cloned)
		t.Fatal(cloned, e)
	}
	other := p.Targets[0].Repository.ID
	connectSync(t, a)
	syncChange(t, a, "sync.upload", map[string]any{})
	connectSync(t, b)
	syncChange(t, b, "sync.download", map[string]any{})
	if _, e = b.Execute(ctx, change("workspace.attach", ws, map[string]any{"root": broot})); e != nil {
		t.Fatal(e)
	}
	if _, e = b.Execute(ctx, change("category.place", ws, map[string]any{"categoryId": cat})); e != nil {
		t.Fatal(e)
	}
	p, e = b.GitPrepare(ctx, change("repo.clone", ws, map[string]any{"repositoryIds": []string{repo, other}, "concurrency": 2}), true)
	if e != nil {
		t.Fatal(e)
	}
	original := b.Git
	b.Git = &gitclient.Client{Run: func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
		for _, arg := range args {
			if arg != "clone" {
				continue
			}
			batches, err := b.GitOperations(ctx, "", "list")
			if err != nil {
				return nil, err
			}
			for _, batch := range batches {
				stage := filepath.Join(batch.Plan.Root, filepath.FromSlash(cloneStagePath(batch.ID, other)))
				if batch.Plan.Plan.ID == p.Plan.ID && dir == stage {
					return nil, domain.Fail("NETWORK_FAILED", "One disposable clone failed.")
				}
			}
			break
		}
		return original.Run(ctx, tool, dir, args...)
	}}
	batch, e := b.GitApply(ctx, p, domain.ID("req"), domain.Hash("partial clones"))
	if e != nil || batch.State != "partially-succeeded" {
		t.Fatal(batch.State, batch.Items, e)
	}
	view, _ := b.Load(ctx)
	_, local := view.Snapshot.Find(ws)
	if binding(local, repo) == nil || binding(local, other) != nil {
		t.Fatal("partial clone fabricated a binding")
	}
	// Reproduce publication whose native and metadata writes outlived the item checkpoint.
	if _, e = b.updateGit(ctx, batch.ID, func(v *GitBatch) error {
		v.State = "failed"
		item := &v.Items[0]
		item.State = "failed"
		item.Published = false
		item.Status = nil
		item.Error = gitProblem(domain.Fail("INTERRUPTED", "Fixture lost the clone publication result."))
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	b.Git = &gitclient.Client{Run: func(context.Context, string, string, ...string) ([]byte, error) {
		t.Error("history recovery executed Git")
		return nil, domain.Fail("GIT_FAILED", "Unexpected Git command during recovery.")
	}}
	for _, action := range []string{"show", "list"} {
		rows, err := b.GitOperations(ctx, batch.ID, action)
		if err != nil || len(rows) != 1 || rows[0].State != "partially-succeeded" ||
			rows[0].Items[0].State != "succeeded" || !rows[0].Items[0].Published || rows[0].Items[1].State != "failed" {
			t.Fatalf("%s did not recover the published clone and partial outcome: %v", action, err)
		}
	}
	b.Git = original
	retry, e := b.GitRetry(ctx, batch.ID, []string{other}, domain.ID("req"), domain.Hash("selected clone retry"), true)
	if e != nil || len(retry.Targets) != 1 {
		t.Fatal(retry, e)
	}
	retried, e := b.GitApply(ctx, retry, domain.ID("req"), domain.Hash("apply clone retry"))
	if e != nil || retried.State != "succeeded" {
		t.Fatal(retried.State, retried.Items, e)
	}
}
func TestRemovedWorkspaceOrphanQuarantineCanRestoreItsWorkspaceShell(t *testing.T) {
	f := syncRemotes(t)
	a, aroot := syncDevice(t, f)
	b, broot := syncDevice(t, f)
	ws, cat, _ := sourceCatalog(t, a, aroot, f)
	ctx := context.Background()
	connectSync(t, a)
	syncChange(t, a, "sync.upload", map[string]any{})
	connectSync(t, b)
	syncChange(t, b, "sync.download", map[string]any{})
	if _, e := b.Execute(ctx, change("workspace.attach", ws, map[string]any{"root": broot})); e != nil {
		t.Fatal(e)
	}
	if _, e := b.Execute(ctx, change("category.place", ws, map[string]any{"categoryId": cat})); e != nil {
		t.Fatal(e)
	}
	_ = os.WriteFile(filepath.Join(broot, "Work", "keep"), []byte("keep"), 0600)
	if _, e := a.Execute(ctx, change("workspace.remove", ws, map[string]any{"removalPolicy": "keep-files"})); e != nil {
		t.Fatal(e)
	}
	syncChange(t, a, "sync.upload", map[string]any{})
	syncChange(t, b, "sync.download", map[string]any{})
	receipt, e := b.Execute(ctx, change("orphan.remove", ws, map[string]any{"entityId": cat, "removalPolicy": "quarantine"}))
	if e != nil {
		t.Fatal(e)
	}
	if _, e = b.Execute(ctx, change("trash.restore", ws, map[string]any{"operationId": receipt.OperationID, "entityId": cat})); e != nil {
		t.Fatal(e)
	}
	v, e := b.Load(ctx)
	if e != nil {
		t.Fatal(e)
	}
	w, local := v.Snapshot.Find(ws)
	if w == nil || local == nil || binding(local, cat) == nil {
		t.Fatal("workspace shell or native binding not restored")
	}
	if restored := binding(local, cat); restored.Orphaned || restored.AppliedRevision == nil {
		t.Fatalf("restored binding is not verified: %+v", restored)
	}
	if raw, _ := os.ReadFile(filepath.Join(broot, "Work", "keep")); string(raw) != "keep" {
		t.Fatal("orphan restore lost files")
	}
}

func TestSyncAcceptanceWALRecoveryDoesNotRepeatPush(t *testing.T) {
	for _, tc := range []struct {
		point, action    string
		alreadyCancelled bool
	}{
		{point: "before-sync-accept", action: "resume"},
		{point: "after-intent", action: "resume"},
		{point: "after-publish", action: "resume"},
		{point: "after-intent", action: "cancel"},
		{point: "after-publish", action: "cancel"},
		{point: "after-publish", action: "resume", alreadyCancelled: true},
	} {
		t.Run(tc.point+"/"+tc.action+fmt.Sprint("/cancelled=", tc.alreadyCancelled), func(t *testing.T) {
			ctx := context.Background()
			f := syncRemotes(t)
			s, root := syncDevice(t, f)
			sourceCatalog(t, s, root, f)
			connectSync(t, s)
			p, e := s.SyncPrepare(ctx, change("sync.upload", "", map[string]any{}), true)
			if e != nil {
				t.Fatal(e)
			}
			s.Fault = func(at string) error {
				if at == tc.point {
					return errors.New("lost metadata reply")
				}
				return nil
			}
			op, e := s.SyncApply(ctx, p, domain.ID("req"), domain.Hash(tc.point))
			if e != nil || op.State != "interrupted" {
				t.Fatal(op.State, e)
			}
			s.Fault = nil
			if tc.alreadyCancelled {
				if _, e = s.syncUpdate(ctx, op.ID, func(v *SyncOperation) error {
					v.State = "cancelled"
					v.Cancel = true
					return nil
				}); e != nil {
					t.Fatal(e)
				}
			}
			pushes := f.Pushes
			run := s.Git.Run
			calls := 0
			s.Git.Run = func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
				calls++
				return run(ctx, tool, dir, args...)
			}
			pendingPath := filepath.Join(s.Directory, "pending.json")
			pending, pendingErr := os.ReadFile(pendingPath)
			rows, inspectErr := s.SyncTransfers(ctx, op.ID)
			wantPhase := "remote-confirmed"
			if tc.point == "after-publish" {
				wantPhase = "local-accepted"
			}
			if inspectErr != nil || len(rows) != 1 || rows[0].Recovery.Phase != wantPhase || calls != 0 {
				t.Fatalf("local recovery phase=%+v, transport calls=%d, err=%v", rows, calls, inspectErr)
			}
			if pendingErr == nil {
				if current, err := os.ReadFile(pendingPath); err != nil || string(current) != string(pending) {
					t.Fatal("the recovery inspection altered the pending write", err)
				}
			}
			result, e := s.SyncOperations(ctx, op.ID, tc.action)
			if e != nil || len(result) != 1 {
				t.Fatalf("recovery after %s returned %d operations: %v", tc.action, len(result), e)
			}
			got := result[0]
			transportAsExpected := (calls == 0) == (tc.point != "before-sync-accept")
			if got.State != "succeeded" || !got.Accepted || got.Cancel || got.Error != nil || !transportAsExpected || pushes != f.Pushes {
				t.Fatalf("recovered state=%s accepted=%t cancelled=%t error=%v transport calls=%d extra pushes=%d",
					got.State, got.Accepted, got.Cancel, got.Error, calls, f.Pushes-pushes)
			}
			recorded, e := s.SyncOperations(ctx, op.ID, "show")
			if e != nil || len(recorded) != 1 || domain.Hash(recorded[0]) != domain.Hash(got) {
				t.Fatal("reconciled acceptance was not persisted", e)
			}
			v, e := s.Load(ctx)
			if e != nil || v.Snapshot.SyncBase == nil || domain.Hash(v.Snapshot.SyncBase) != v.Snapshot.CatalogRevision() {
				t.Fatal("baseline and catalog were not accepted atomically", e)
			}
		})
	}
}

func TestSyncCancelledBeforePushAdmissionDoesNotPush(t *testing.T) {
	ctx := context.Background()
	f := syncRemotes(t)
	s, root := syncDevice(t, f)
	sourceCatalog(t, s, root, f)
	connectSync(t, s)
	p, err := s.SyncPrepare(ctx, change("sync.upload", "", map[string]any{}), true)
	if err != nil {
		t.Fatal(err)
	}
	request := domain.ID("req")
	var stoppedID string
	run := s.Git.Run
	s.Git.Run = func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
		raw, err := run(ctx, tool, dir, args...)
		if err != nil || !slices.Contains(args, "commit-tree") {
			return raw, err
		}
		ops, err := s.SyncOperations(ctx, "", "list")
		if err != nil {
			return nil, err
		}
		for _, op := range ops {
			if op.RequestID == request {
				rows, err := s.SyncOperations(ctx, op.ID, "cancel")
				if err != nil {
					return nil, err
				}
				if len(rows) != 1 || !rows[0].Cancel || rows[0].Commit != "" {
					t.Fatal("cancel was not recorded before the push checkpoint")
				}
				stoppedID = op.ID
				return raw, nil
			}
		}
		t.Fatal("the running upload journal was not found")
		return nil, nil
	}
	op, err := s.SyncApply(ctx, p, request, domain.Hash("pre-push cancellation"))
	if err != nil || stoppedID == "" || op.ID != stoppedID || op.State != "cancelled" || op.Accepted || op.Commit != "" || f.Pushes != 0 {
		t.Fatalf("expected cancellation before push: state=%s accepted=%t pushes=%d err=%v", op.State, op.Accepted, f.Pushes, err)
	}
	if refs := gitFixture(t, f.Catalog, "for-each-ref", "--format=%(refname)", "refs/heads/main"); refs != "" {
		t.Fatalf("cancelled upload left an unexpected remote branch: %s", refs)
	}
}

func TestSyncCancellationPollRetriesFailedChecks(t *testing.T) {
	readFailure := syncCancellationCheckError("read", &os.PathError{Op: "open", Path: "private-path", Err: syscall.EACCES})
	if !strings.Contains(readFailure.Error(), syscall.EACCES.Error()) || strings.Contains(readFailure.Error(), "private-path") {
		t.Fatalf("expected the OS cause without the local path: %v", readFailure)
	}
	validationFailure := syncCancellationCheckError("validate", domain.Fail("SCHEMA_INVALID", "The operation identity does not match."))
	busy := domain.Fail("STATE_LOCKED", "The store is busy.")
	unsupported := syncCancellationCheckError("validate", domain.Fail("SCHEMA_UNSUPPORTED", "The format is unsupported."))
	for _, scenario := range []struct {
		name       string
		checks     []error
		cancelCode string
		cause      error
	}{
		{"successful read resets retries", []error{readFailure, readFailure, nil, readFailure, nil, nil}, "CANCELLED", nil},
		{"persistent failures preserve their cause", []error{readFailure, busy, readFailure, validationFailure}, "SCHEMA_INVALID", validationFailure},
		{"explicit stop after a read failure", []error{readFailure, nil}, "CANCELLED", nil},
		{"unsupported record stops immediately", []error{unsupported}, "SCHEMA_UNSUPPORTED", unsupported},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			ctx, deadline := context.WithTimeout(t.Context(), 5*time.Second)
			defer deadline()
			work, cancel := context.WithCancelCause(ctx)
			defer cancel(nil)
			calls := 0
			watchSyncCancellation(work, cancel, func(context.Context) (bool, error) {
				if calls == len(scenario.checks) {
					t.Fatal("the monitor kept checking after it should have stopped")
				}
				err := scenario.checks[calls]
				calls++
				return calls == len(scenario.checks) && err == nil, err
			})
			cause := context.Cause(work)
			if calls != len(scenario.checks) {
				t.Fatalf("read %d times instead of %d: %v", calls, len(scenario.checks), cause)
			}
			requireCode(t, cause, scenario.cancelCode)
			if scenario.cause != nil && cause != scenario.cause {
				t.Fatalf("lost the original monitor failure: %v", cause)
			}
		})
	}
}

func TestSyncCancellationPollStopsBlockedTransport(t *testing.T) {
	for _, scenario := range []string{"cancel requested", "journal missing", "journal invalid", "store busy before cancel"} {
		t.Run(scenario, func(t *testing.T) {
			ctx := context.Background()
			f := syncRemotes(t)
			s, _ := syncDevice(t, f)
			connectSync(t, s)
			p, err := s.SyncPrepare(ctx, change("sync.upload", "", map[string]any{}), true)
			if err != nil {
				t.Fatal(err)
			}
			request := domain.ID("req")
			stopped := false
			run := s.Git.Run
			s.Git.Run = func(work context.Context, tool, dir string, args ...string) ([]byte, error) {
				command := "ls-remote"
				if scenario == "journal invalid" {
					command = "push"
				}
				if !slices.Contains(args, command) {
					return run(work, tool, dir, args...)
				}
				ops, err := s.SyncOperations(ctx, "", "list")
				if err != nil {
					t.Fatal(err)
				}
				var id string
				for _, op := range ops {
					if op.RequestID == request {
						id = op.ID
						break
					}
				}
				if id == "" {
					t.Fatal("missing running journal before transport")
				}
				if scenario == "store busy before cancel" {
					err := s.locked(ctx, true, func(*os.Root) error {
						select {
						case <-work.Done():
							t.Error("metadata lock contention cancelled catalog transport")
						case <-time.After(5500 * time.Millisecond):
						}
						return nil
					})
					if err != nil {
						t.Fatal(err)
					}
				}
				journal := "sync-operations/" + id + ".json"
				switch scenario {
				case "journal missing":
					err = s.locked(ctx, true, func(root *os.Root) error {
						return root.Remove(journal)
					})
				case "journal invalid":
					var original []byte
					err = s.locked(ctx, true, func(root *os.Root) error {
						var e error
						original, e = read(root, journal)
						if e != nil {
							return e
						}
						var document map[string]any
						if e = json.Unmarshal(original, &document); e != nil {
							return e
						}
						document["cancelRequested"] = "invalid"
						raw, e := domain.Encode(document)
						if e != nil {
							return e
						}
						return atomic(root, journal, raw)
					})
					defer func() {
						// Restore the record so the worker can persist its diagnostic.
						if err := s.locked(ctx, true, func(root *os.Root) error {
							return atomic(root, journal, original)
						}); err != nil {
							t.Error(err)
						}
					}()
				default:
					_, err = s.SyncOperations(ctx, id, "cancel")
				}
				if err != nil {
					t.Fatal(err)
				}
				select {
				case <-work.Done():
					stopped = true
					return nil, work.Err()
				case <-time.After(3 * time.Second):
					return nil, domain.Fail("NETWORK_FAILED", "The cancellation poll did not stop transport.")
				}
			}
			op, err := s.SyncApply(ctx, p, request, domain.Hash(scenario))
			if !stopped || op.Accepted || f.Pushes != 0 {
				t.Fatalf("transport stopped=%t accepted=%t pushes=%d err=%v", stopped, op.Accepted, f.Pushes, err)
			}
			if scenario == "journal missing" {
				requireCode(t, err, "RESOURCE_NOT_FOUND")
				if !strings.Contains(err.Error(), "Could not read the catalog cancellation record") {
					t.Fatalf("failure to save the journal hid the read error: %v", err)
				}
			} else if scenario == "journal invalid" {
				if err != nil || op.State != "interrupted" || op.Commit == "" || op.Error == nil ||
					op.Error.Code != "SCHEMA_INVALID" || !strings.Contains(op.Error.Message, "Could not validate the catalog cancellation record") {
					t.Fatalf("expected a recorded validation failure after push intent: %+v, %v", op.Error, err)
				}
				rows, err := s.SyncOperations(ctx, op.ID, "show")
				if err != nil || len(rows) != 1 || rows[0].Error == nil || *rows[0].Error != *op.Error {
					t.Fatalf("failure did not survive a journal read: %v", err)
				}
			} else if err != nil || op.State != "cancelled" {
				t.Fatalf("expected a cancelled transfer, got %q: %v", op.State, err)
			}
		})
	}
}

func TestSyncCancellationKeepsLeaseUntilWorkerStopsAndDoesNotAccept(t *testing.T) {
	f := syncRemotes(t)
	s, root := syncDevice(t, f)
	sourceCatalog(t, s, root, f)
	connectSync(t, s)
	p, e := s.SyncPrepare(context.Background(), change("sync.upload", "", map[string]any{}), true)
	if e != nil {
		t.Fatal(e)
	}
	before, _ := os.ReadFile(filepath.Join(s.Directory, "state.json"))
	s.Fault = func(at string) error {
		if at != "before-sync-accept" {
			return nil
		}
		ops, e := s.SyncOperations(context.Background(), "", "list")
		if e != nil {
			t.Fatal(e)
		}
		var active string
		for _, op := range ops {
			if op.State == "running" {
				active = op.ID
			}
		}
		stopped, e := s.SyncOperations(context.Background(), active, "cancel")
		if e != nil || len(stopped) != 1 || stopped[0].State != "running" || !stopped[0].Cancel {
			t.Fatal(stopped, e)
		}
		e = s.locked(context.Background(), false, func(root *os.Root) error { return s.guardOperations(root) })
		requireCode(t, e, "STATE_LOCKED")
		return nil
	}
	op, e := s.SyncApply(context.Background(), p, domain.ID("req"), domain.Hash("cancel"))
	if e != nil || op.Accepted || op.State != "interrupted" {
		t.Fatal(op, e)
	}
	s.Fault = nil
	after, _ := os.ReadFile(filepath.Join(s.Directory, "state.json"))
	if string(before) != string(after) {
		t.Fatal("stopped transfer accepted metadata")
	}
	if _, e = s.SyncOperations(context.Background(), op.ID, "cancel"); e != nil {
		t.Fatal(e)
	}
	_, e = s.SyncOperations(context.Background(), op.ID, "resume")
	requireCode(t, e, "PLAN_BLOCKED")
	if f.Pushes != 1 {
		t.Fatal("stop repeated a remote effect")
	}
}

func TestAcceptedCatalogDisappearanceAndMissingBaselineBlockWrites(t *testing.T) {
	f := syncRemotes(t)
	s, root := syncDevice(t, f)
	sourceCatalog(t, s, root, f)
	connectSync(t, s)
	syncChange(t, s, "sync.upload", map[string]any{})
	before, _ := os.ReadFile(filepath.Join(s.Directory, "state.json"))
	seed := filepath.Join(t.TempDir(), "seed")
	gitFixture(t, filepath.Dir(seed), "clone", f.Catalog, seed)
	gitFixture(t, seed, "config", "user.name", "Fixture")
	gitFixture(t, seed, "config", "user.email", "fixture@example.invalid")
	gitFixture(t, seed, "rm", "catalog.json")
	gitFixture(t, seed, "commit", "-m", "remove catalog")
	gitFixture(t, seed, "push")
	_, e := s.SyncPrepare(context.Background(), change("sync.upload", "", map[string]any{}), true)
	requireCode(t, e, "SCHEMA_INVALID")
	after, _ := os.ReadFile(filepath.Join(s.Directory, "state.json"))
	if string(before) != string(after) || f.Pushes != 1 {
		t.Fatal("missing accepted remote content was replaced")
	}
	var raw map[string]any
	_ = json.Unmarshal(before, &raw)
	delete(raw, "syncBase")
	broken, _ := json.Marshal(raw)
	if e = os.WriteFile(filepath.Join(s.Directory, "state.json"), broken, 0600); e != nil {
		t.Fatal(e)
	}
	_, e = s.SyncPrepare(context.Background(), change("sync.upload", "", map[string]any{}), true)
	requireCode(t, e, "SCHEMA_INVALID")
	after, _ = os.ReadFile(filepath.Join(s.Directory, "state.json"))
	if string(after) != string(broken) {
		t.Fatal("missing baseline was silently reconstructed")
	}
}

func TestUnknownSyncJournalIsPreservedAndBlocksLocalMutation(t *testing.T) {
	f := syncRemotes(t)
	s, root := syncDevice(t, f)
	ws, _, _ := sourceCatalog(t, s, root, f)
	connectSync(t, s)
	ops, e := s.SyncOperations(context.Background(), "", "list")
	if e != nil || len(ops) != 1 {
		t.Fatal(ops, e)
	}
	path := filepath.Join(s.Directory, "sync-operations", ops[0].ID+".json")
	raw, _ := os.ReadFile(path)
	var value map[string]any
	_ = json.Unmarshal(raw, &value)
	value["schemaVersion"] = 999
	broken, _ := json.Marshal(value)
	if e = os.WriteFile(path, broken, 0600); e != nil {
		t.Fatal(e)
	}
	before, _ := os.ReadFile(filepath.Join(s.Directory, "state.json"))
	_, e = s.Execute(context.Background(), change("workspace.rename", ws, map[string]any{"name": "Blocked"}))
	if e == nil {
		t.Fatal("unsupported sync journal allowed a mutation")
	}
	after, _ := os.ReadFile(filepath.Join(s.Directory, "state.json"))
	evidence, _ := os.ReadFile(path)
	if string(before) != string(after) || string(broken) != string(evidence) {
		t.Fatal("unknown evidence was rewritten")
	}
}

func TestAcceptPlacementsGitLabOrigin(t *testing.T) {
	ws, id := domain.ID("ws"), domain.ID("repo")
	catalog := func(project string) domain.Catalog {
		c := domain.EmptyCatalog()
		c.Workspaces = []domain.Workspace{{ID: ws, Name: "Test", Repositories: []domain.Repository{{ID: id, DirectoryName: "project"}}}}
		mappings := map[string]string{}
		if project != "" {
			mappings[id] = project
		}
		return domain.UpgradeCatalog(c, mappings)
	}
	before := catalog("org/old")
	applied := domain.Hash(before)
	for _, project := range []string{"org/new", "", "org/old"} {
		target := domain.Snapshot{Catalog: catalog(project), Local: domain.LocalState{Workspaces: []domain.LocalWorkspace{{WorkspaceID: ws, Bindings: []domain.Binding{{EntityID: id, Kind: "repository", ActualPath: "project", AppliedRevision: &applied}}}}}}
		(&Store{}).acceptPlacements(&target, before)
		b := target.Local.Workspaces[0].Bindings[0]
		if b.Orphaned || hasRecordedPlacement(&b, "project") != (project == "org/old") {
			t.Errorf("origin %q: unexpected placement %+v", project, b)
		}
	}
}
