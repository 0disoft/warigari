package storage

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	syncatomic "sync/atomic"
	"testing"
	"time"
	"warigari/internal/adapters/fileops"
	"warigari/internal/adapters/gitclient"
	"warigari/internal/domain"
)

func gitFixture(t *testing.T, dir string, args ...string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		args = append([]string{"-c", "core.longpaths=true"}, args...)
	}
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "GIT_") {
			cmd.Env = append(cmd.Env, e)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	out, e := cmd.CombinedOutput()
	if e != nil {
		t.Fatalf("fixture: %v %s", e, out)
	}
	return strings.TrimSpace(string(out))
}

func reportCloneFailure(t *testing.T, batch GitBatch) {
	t.Helper()
	for _, item := range batch.Items {
		if item.Error != nil {
			stage := filepath.Join(batch.Plan.Root, filepath.FromSlash(cloneStagePath(batch.ID, item.EntityID)))
			_, marker := os.Stat(filepath.Join(stage, ".git", "HEAD"))
			t.Logf("clone item %s: %s: %s; staged Git HEAD: %v", item.EntityID, item.Error.Code, item.Error.Message, marker)
		}
	}
}
func gitWorkspace(t *testing.T) (*Store, string, string, string) {
	t.Helper()
	s, root, workspace := registeredFixture(t)
	remote := filepath.Join(t.TempDir(), "remote.git")
	gitFixture(t, root, "init", "--bare", "--initial-branch=main", remote)
	gitFixture(t, root, "clone", remote, "project")
	dir := filepath.Join(root, "project")
	gitFixture(t, dir, "config", "user.name", "Fixture")
	gitFixture(t, dir, "config", "user.email", "fixture@example.invalid")
	_ = os.WriteFile(filepath.Join(dir, "file"), []byte("preserve"), 0600)
	gitFixture(t, dir, "add", ".")
	gitFixture(t, dir, "commit", "-m", "initial")
	gitFixture(t, dir, "push", "-u", "origin", "main")
	_, e := s.Execute(context.Background(), change("repo.add", workspace, map[string]any{"relativePath": "project", "categoryId": nil}))
	if e != nil {
		t.Fatal(e)
	}
	v, e := s.Load(context.Background())
	if e != nil {
		t.Fatal(e)
	}
	w, _ := v.Snapshot.Find(workspace)
	return s, root, workspace, w.Repositories[0].ID
}
func TestGitPlansRealStatusPartialBatchAndSelectiveRetry(t *testing.T) {
	s, root, ws, id := gitWorkspace(t)
	ctx := context.Background()
	view, e := s.Load(ctx)
	if e != nil {
		t.Fatal(e)
	}
	w, _ := view.Snapshot.Find(ws)
	_ = w
	p, e := s.GitPrepare(ctx, change("repo.fetch", ws, map[string]any{"repositoryIds": []string{id}}), true)
	if e != nil {
		t.Fatal("prepare", e)
	}
	b, e := s.GitApply(ctx, p, domain.ID("req"), domain.Hash("execute"))
	if e != nil || b.State != "succeeded" {
		t.Fatal("apply", b, e)
	}
	known, e := s.GitPlan(ctx, p.Plan.ID)
	if e != nil || known == nil || known.Plan.State != "applied" {
		t.Fatal("completed Git plan remains ready", known, e)
	}
	if b.Items[0].Status == nil || b.Items[0].Status.State != "fresh" {
		t.Fatal("fresh fetch missing", b)
	}
	data, e := s.GitStatus(ctx, ws, []string{id}, false, false)
	if e != nil {
		t.Fatal(e)
	}
	if len(data["repositories"].([]gitclient.Status)) != 1 {
		t.Fatal(data)
	}
	original := gitFixture(t, filepath.Join(root, "project"), "rev-parse", "HEAD")
	again, e := s.GitApply(ctx, p, domain.ID("req"), domain.Hash("alias"))
	if e != nil || again.ID != b.ID {
		t.Fatal("duplicate execution", again, e)
	}
	if gitFixture(t, filepath.Join(root, "project"), "rev-parse", "HEAD") != original {
		t.Fatal("fetch changed worktree HEAD")
	}
	_, e = s.GitRetry(ctx, b.ID, []string{id}, domain.ID("req"), domain.Hash("retry"), true)
	requireCode(t, e, "INVALID_ARGUMENT")
	// A detached selection fails independently while a healthy repository still completes.
	second := filepath.Join(root, "second")
	gitFixture(t, root, "clone", gitFixture(t, filepath.Join(root, "project"), "remote", "get-url", "origin"), second)
	gitFixture(t, second, "checkout", "--detach")
	_, e = s.Execute(ctx, change("repo.add", ws, map[string]any{"relativePath": "second", "categoryId": nil}))
	if e != nil {
		t.Fatal(e)
	}
	p, e = s.GitPrepare(ctx, change("repo.fetch", ws, map[string]any{"all": true, "concurrency": 2}), true)
	if e != nil {
		t.Fatal(e)
	}
	b, e = s.GitApply(ctx, p, domain.ID("req"), domain.Hash("batch"))
	if e != nil || b.State != "partially-succeeded" {
		t.Fatal(b, e)
	}
	failed := ""
	for _, item := range b.Items {
		if item.State == "failed" {
			failed = item.EntityID
		}
	}
	if failed == "" {
		t.Fatal("failed item missing")
	}
	retry, e := s.GitRetry(ctx, b.ID, []string{failed}, domain.ID("req"), domain.Hash("selective"), true)
	if e != nil || len(retry.Targets) != 1 || retry.Targets[0].Repository.ID != failed {
		t.Fatal(retry, e)
	}
}
func TestGitLeaseCancellationAndNoGlobalNetworkLock(t *testing.T) {
	s, _, ws, id := gitWorkspace(t)
	ctx := context.Background()
	p, e := s.GitPrepare(ctx, change("repo.fetch", ws, map[string]any{"repositoryIds": []string{id}}), true)
	if e != nil {
		t.Fatal(e)
	}
	overlap, e := s.GitPrepare(ctx, change("repo.fetch", ws, map[string]any{"repositoryIds": []string{id}}), true)
	if e != nil {
		t.Fatal(e)
	}
	started := make(chan struct{})
	var calls syncatomic.Int32
	s.Git = &gitclient.Client{Run: func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
		for _, arg := range args {
			if arg == "fetch" {
				calls.Add(1)
				close(started)
				<-ctx.Done()
				return nil, domain.Fail("CANCELLED", "Fixture cancelled.")
			}
		}
		return gitclient.Execute(ctx, tool, dir, args...)
	}}
	done := make(chan GitBatch)
	go func() {
		b, e := s.GitApply(ctx, p, domain.ID("req"), domain.Hash("run"))
		if e != nil {
			t.Error(e)
		}
		done <- b
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("fetch did not start")
	}
	// Inspection obtains the metadata lock while the network process is waiting.
	batches, e := s.GitOperations(ctx, "", "list")
	if e != nil || len(batches) != 1 {
		t.Fatal(batches, e)
	}
	_, e = s.Prepare(ctx, change("category.add", ws, map[string]any{"name": "Blocked", "parentId": nil}), true)
	requireCode(t, e, "STATE_LOCKED")
	_, e = s.GitApply(ctx, overlap, domain.ID("req"), domain.Hash("duplicate"))
	requireCode(t, e, "STATE_LOCKED")
	if _, e = s.GitOperations(ctx, batches[0].ID, "cancel"); e != nil {
		t.Fatal(e)
	}
	select {
	case b := <-done:
		if b.State != "cancelled" {
			t.Fatal(b.State)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancellation did not stop Git")
	}
	if calls.Load() != 1 {
		t.Fatal("duplicate Git call")
	}
}
func TestCloneUsesStagingNoClobberAndStableIdentity(t *testing.T) {
	s, root, ws, _ := gitWorkspace(t)
	ctx := context.Background()
	remote := gitFixture(t, filepath.Join(root, "project"), "remote", "get-url", "origin")
	var clones syncatomic.Int32
	s.Git = &gitclient.Client{Run: func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
		copyArgs := append([]string{}, args...)
		clone := false
		for i, arg := range copyArgs {
			if arg == "clone" {
				clone = true
			}
			if arg == "https://github.com/developer/fixture.git" {
				copyArgs[i] = remote
			}
		}
		out, e := gitclient.Execute(ctx, tool, dir, copyArgs...)
		if clone && e == nil {
			clones.Add(1)
			gitFixture(t, dir, "remote", "set-url", "origin", "https://github.com/developer/fixture.git")
		}
		return out, e
	}}
	p, e := s.GitPrepare(ctx, change("repo.clone", ws, map[string]any{"github": "developer/fixture", "directoryName": "cloned", "categoryId": nil}), true)
	if e != nil {
		t.Fatal(e)
	}
	if _, e = os.Stat(filepath.Join(root, "cloned")); !os.IsNotExist(e) {
		t.Fatal("preview created destination")
	}
	b, e := s.GitApply(ctx, p, domain.ID("req"), domain.Hash("clone"))
	if e != nil || b.State != "succeeded" {
		if len(b.Items) == 1 {
			t.Fatalf("clone: %s, error %v, item error %+v", b.State, e, b.Items[0].Error)
		}
		t.Fatal("clone", e, b.State, b.Items)
	}
	if content, e := os.ReadFile(filepath.Join(root, "cloned", "file")); e != nil || string(content) != "preserve" {
		t.Fatal("clone lost content", e)
	}
	view, e := s.Load(ctx)
	if e != nil {
		t.Fatal(e)
	}
	_, local := view.Snapshot.Find(ws)
	if binding(local, p.Targets[0].Repository.ID) == nil {
		t.Fatal("clone binding missing")
	}
	_, e = s.GitApply(ctx, p, domain.ID("req"), domain.Hash("replay"))
	if e != nil || clones.Load() != 1 {
		t.Fatal("clone was replayed", e)
	}
	p, e = s.GitPrepare(ctx, change("repo.clone", ws, map[string]any{"github": "developer/fixture", "directoryName": "occupied", "categoryId": nil}), true)
	if e != nil {
		t.Fatal(e)
	}
	if e = os.Mkdir(filepath.Join(root, "occupied"), 0700); e != nil {
		t.Fatal(e)
	}
	_, e = s.GitApply(ctx, p, domain.ID("req"), domain.Hash("occupied"))
	requireCode(t, e, "PLAN_STALE")
	if clones.Load() != 1 {
		t.Fatal("occupied clone ran transport")
	}
}
func TestGitPlanStaleIdentityAndUnknownJournalBlockWrites(t *testing.T) {
	s, root, ws, id := gitWorkspace(t)
	ctx := context.Background()
	p, e := s.GitPrepare(ctx, change("repo.pull", ws, map[string]any{"repositoryIds": []string{id}}), true)
	if e != nil {
		t.Fatal(e)
	}
	gitFixture(t, filepath.Join(root, "project"), "config", "branch.main.merge", "refs/heads/changed")
	_, e = s.GitApply(ctx, p, domain.ID("req"), domain.Hash("changed"))
	requireCode(t, e, "PLAN_STALE")
	if e = os.MkdirAll(filepath.Join(s.Directory, "git-operations"), 0700); e != nil {
		t.Fatal(e)
	}
	raw := []byte(`{"format":"warigari.git-batch","schemaVersion":999}`)
	journal := filepath.Join(s.Directory, "git-operations", domain.ID("op")+".json")
	if e = os.WriteFile(journal, raw, 0600); e != nil {
		t.Fatal(e)
	}
	_, e = s.Prepare(ctx, change("category.add", ws, map[string]any{"name": "blocked", "parentId": nil}), true)
	if e == nil {
		t.Fatal("unknown Git evidence ignored")
	}
	actual, _ := os.ReadFile(journal)
	if string(actual) != string(raw) {
		t.Fatal("journal overwritten")
	}
}
func TestInterruptedClonePublicationReconcilesWithoutAnotherClone(t *testing.T) {
	s, root, ws, _ := gitWorkspace(t)
	ctx := context.Background()
	remote := gitFixture(t, filepath.Join(root, "project"), "remote", "get-url", "origin")
	var calls syncatomic.Int32
	s.Git = &gitclient.Client{Run: func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
		args = append([]string{}, args...)
		cloning := false
		for i, arg := range args {
			if arg == "clone" {
				cloning = true
			}
			if arg == "https://github.com/developer/fixture.git" {
				args[i] = remote
			}
		}
		raw, e := gitclient.Execute(ctx, tool, dir, args...)
		if cloning && e == nil {
			calls.Add(1)
			gitFixture(t, dir, "remote", "set-url", "origin", "https://github.com/developer/fixture.git")
		}
		return raw, e
	}}
	p, e := s.GitPrepare(ctx, change("repo.clone", ws, map[string]any{"github": "developer/fixture", "directoryName": "interrupted", "categoryId": nil}), true)
	if e != nil {
		t.Fatal(e)
	}
	s.Fault = func(point string) error {
		if point == "after-intent" {
			return domain.Fail("INTERRUPTED", "Fixture interruption after native clone placement.")
		}
		return nil
	}
	b, e := s.GitApply(ctx, p, domain.ID("req"), domain.Hash("interrupted"))
	if e != nil {
		t.Fatal(e)
	}
	if b.State == "succeeded" {
		t.Fatal("interrupted metadata claimed success")
	}
	s.Fault = nil
	if _, e = s.Load(ctx); e != nil {
		t.Fatal(e)
	}
	history, e := s.GitOperations(ctx, b.ID, "show")
	if e != nil || len(history) != 1 || !history[0].Items[0].Published || history[0].State != "succeeded" {
		reportCloneFailure(t, b)
		t.Fatal("reconciliation", history, e)
	}
	view, e := s.Load(ctx)
	if e != nil {
		t.Fatal(e)
	}
	_, local := view.Snapshot.Find(ws)
	if binding(local, p.Targets[0].Repository.ID) == nil {
		t.Fatal("actual clone has no native binding")
	}
	if calls.Load() != 1 {
		t.Fatal("recovery replayed clone")
	}
}

func TestReconcilePreservesLegacyCloneStage(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	const destination = "existing"
	operationID, repoID := domain.ID("op"), domain.ID("repo")
	legacyStage := cloneStages + "/" + operationID + "/" + repoID
	for _, dir := range []string{destination, legacyStage, cloneStagePath(operationID, repoID)} {
		if err = root.MkdirAll(filepath.FromSlash(dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	rootID, err := fileops.ID(root, ".")
	if err != nil {
		t.Fatal(err)
	}
	stageID, err := fileops.ID(root, legacyStage)
	if err != nil {
		t.Fatal(err)
	}
	batch := GitBatch{
		ID: operationID,
		Plan: GitPlan{
			Command: "repo.clone", Root: root.Name(), RootIdentity: rootID,
			Targets: []GitTarget{{Repository: domain.Repository{ID: repoID}, Path: destination}},
		},
		Items: []GitItem{{EntityID: repoID, StageIdentity: stageID}},
	}
	if err = (&Store{}).reconcileClone(nil, &batch); err != nil {
		t.Fatal(err)
	}
	if batch.Items[0].Published {
		t.Fatal("legacy staged clone was treated as published")
	}
}
func TestGitBatchBoundsParallelWork(t *testing.T) {
	s, root, ws, _ := gitWorkspace(t)
	ctx := context.Background()
	remote := gitFixture(t, filepath.Join(root, "project"), "remote", "get-url", "origin")
	for _, name := range []string{"two", "three"} {
		gitFixture(t, root, "clone", remote, name)
		if _, e := s.Execute(ctx, change("repo.add", ws, map[string]any{"relativePath": name, "categoryId": nil})); e != nil {
			t.Fatal(e)
		}
	}
	p, e := s.GitPrepare(ctx, change("repo.fetch", ws, map[string]any{"all": true, "concurrency": 2}), true)
	if e != nil {
		t.Fatal(e)
	}
	var active, maximum syncatomic.Int32
	started := make(chan struct{}, 3)
	release := make(chan struct{})
	s.Git = &gitclient.Client{Run: func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
		fetch := false
		for _, arg := range args {
			fetch = fetch || arg == "fetch"
		}
		if fetch {
			n := active.Add(1)
			for {
				old := maximum.Load()
				if old >= n || maximum.CompareAndSwap(old, n) {
					break
				}
			}
			started <- struct{}{}
			select {
			case <-release:
			case <-ctx.Done():
			}
			defer active.Add(-1)
		}
		return gitclient.Execute(ctx, tool, dir, args...)
	}}
	done := make(chan GitBatch)
	go func() {
		b, e := s.GitApply(ctx, p, domain.ID("req"), domain.Hash("parallel"))
		if e != nil {
			t.Error(e)
		}
		done <- b
	}()
	for i := 0; i < 2; i++ {
		select {
		case <-started:
		case <-time.After(5 * time.Second):
			close(release)
			t.Fatal("independent work did not reach parallel execution")
		}
	}
	if maximum.Load() != 2 {
		close(release)
		t.Fatal("concurrency bound was not respected")
	}
	close(release)
	select {
	case b := <-done:
		if b.State != "succeeded" || maximum.Load() > 2 {
			t.Fatal(b.State, maximum.Load())
		}
	case <-time.After(5 * time.Second):
		t.Fatal("batch did not complete")
	}
}
