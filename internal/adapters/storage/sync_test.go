package storage

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
	if _, e = b.Execute(ctx, change("workspace.attach", ws, map[string]any{"root": broot})); e != nil {
		t.Fatal(e)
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
	if raw, _ := os.ReadFile(filepath.Join(broot, "Work", "keep")); string(raw) != "keep" {
		t.Fatal("orphan restore lost files")
	}
}

func TestSyncAcceptanceWALRecoveryDoesNotRepeatPush(t *testing.T) {
	for _, point := range []string{"after-intent", "after-publish"} {
		t.Run(point, func(t *testing.T) {
			f := syncRemotes(t)
			s, root := syncDevice(t, f)
			sourceCatalog(t, s, root, f)
			connectSync(t, s)
			p, e := s.SyncPrepare(context.Background(), change("sync.upload", "", map[string]any{}), true)
			if e != nil {
				t.Fatal(e)
			}
			s.Fault = func(at string) error {
				if at == point {
					return errors.New("lost metadata reply")
				}
				return nil
			}
			op, e := s.SyncApply(context.Background(), p, domain.ID("req"), domain.Hash(point))
			if e != nil || op.State != "interrupted" {
				t.Fatal(op.State, e)
			}
			s.Fault = nil
			pushes := f.Pushes
			resumed, e := s.SyncOperations(context.Background(), op.ID, "resume")
			if e != nil || len(resumed) != 1 || !resumed[0].Accepted || pushes != f.Pushes {
				t.Fatal(resumed, e, pushes, f.Pushes)
			}
			v, e := s.Load(context.Background())
			if e != nil || v.Snapshot.SyncBase == nil || domain.Hash(v.Snapshot.SyncBase) != v.Snapshot.CatalogRevision() {
				t.Fatal("baseline and catalog were not accepted atomically", e)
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
