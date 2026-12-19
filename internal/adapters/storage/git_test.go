package storage

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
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

func TestExplicitSamePathRepositoryBindingClearsOrphan(t *testing.T) {
	ctx := context.Background()
	s, _, workspace, repo := gitWorkspace(t)
	if err := s.locked(ctx, true, func(root *os.Root) error {
		view, err := s.load(root, true)
		if err != nil {
			return err
		}
		target := domain.Clone(view.Snapshot)
		_, local := target.Find(workspace)
		b := binding(local, repo)
		b.Orphaned, b.AppliedRevision = true, nil
		return s.commit(root, view, target)
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Execute(ctx, change("repo.bind", workspace, map[string]any{"repositoryId": repo, "relativePath": "project"})); err != nil {
		t.Fatal(err)
	}
	view, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, local := view.Snapshot.Find(workspace)
	b := binding(local, repo)
	if b == nil || b.Orphaned || b.AppliedRevision == nil || b.ActualPath != "project" {
		t.Fatalf("explicit rebind did not recover verified placement: %+v", b)
	}
}

func TestGitStatusWithRevisionRangeFilename(t *testing.T) {
	store, root, workspace, repo := gitWorkspace(t)
	project := filepath.Join(root, "project")
	const name = "HEAD...@{upstream}"
	if err := os.WriteFile(filepath.Join(project, name), []byte("local"), 0600); err != nil {
		t.Fatal(err)
	}
	gitFixture(t, project, "add", "--", name)
	gitFixture(t, project, "commit", "-m", "add file named like the comparison range")

	data, err := store.GitStatus(t.Context(), workspace, []string{repo}, false, false)
	if err != nil {
		t.Fatal(err)
	}
	row := data["repositories"].([]gitclient.Status)[0]
	if row.Error != nil || row.Dirty || row.Incoming == nil || *row.Incoming != 0 || row.Outgoing == nil || *row.Outgoing != 1 {
		t.Fatalf("expected a clean checkout one commit ahead: %+v, error: %+v", row, row.Error)
	}
}

func TestGitStatusCachedDistinguishesMissingObservationFromMissingCheckout(t *testing.T) {
	s, root, workspace, id := gitWorkspace(t)
	check := func(code string) {
		t.Helper()
		data, err := s.GitStatus(t.Context(), workspace, []string{id}, false, true)
		if err != nil {
			t.Fatal(err)
		}
		rows := data["repositories"].([]gitclient.Status)
		if len(rows) != 1 || rows[0].RepositoryID != id || rows[0].State != "unavailable" ||
			rows[0].Incoming != nil || rows[0].Outgoing != nil || rows[0].Error == nil {
			t.Fatalf("expected one unavailable status with unknown counts: %+v", rows)
		}
		if rows[0].Error.Code != code {
			t.Errorf("expected %s, got %+v", code, rows[0].Error)
		}
	}
	check("RESOURCE_NOT_FOUND")
	if err := os.Rename(filepath.Join(root, "project"), filepath.Join(root, "moved")); err != nil {
		t.Fatal(err)
	}
	check("BINDING_AMBIGUOUS")
}

func TestGitStatusAllWithExplicitSelectionCountsEachRepositoryOnce(t *testing.T) {
	s, _, workspace, id := gitWorkspace(t)
	ids := []string{id}
	request := map[string]any{"apiVersion": 1, "requestId": domain.ID("req"), "workspaceId": workspace,
		"mode": "execute", "command": "repo.status", "arguments": map[string]any{"all": true, "repositoryIds": ids}}
	if err := s.Validator.CheckTyped("request", request, nil); err != nil {
		t.Fatal(err)
	}
	for _, cached := range []bool{false, true} {
		data, err := s.GitStatus(t.Context(), workspace, ids, true, cached)
		if err != nil {
			t.Fatal(err)
		}
		rows := data["repositories"].([]gitclient.Status)
		totals := data["totals"].(map[string]any)
		if len(rows) != 1 || rows[0].RepositoryID != id || totals["repositoryCount"] != 1 || totals["knownCount"] != 1 {
			t.Fatalf("cached=%v: got %d rows and totals %v", cached, len(rows), totals)
		}
	}
	_, err := s.GitStatus(t.Context(), workspace, []string{domain.ID("repo")}, true, false)
	requireCode(t, err, "RESOURCE_NOT_FOUND")
}

func TestGitStatusReadsWorkspaceAboveBatchLimit(t *testing.T) {
	s, _, workspace, tracked := gitWorkspace(t)
	ctx := context.Background()
	ids := []string{tracked}
	err := s.locked(ctx, true, func(root *os.Root) error {
		base, err := s.load(root, true)
		if err != nil {
			return err
		}
		target := domain.Clone(base.Snapshot)
		w, _ := target.Find(workspace)
		for i := range 128 {
			id := domain.ID("repo")
			w.Repositories = append(w.Repositories, domain.Repository{
				ID: id, DirectoryName: fmt.Sprintf("pending-%03d", i),
			})
			ids = append(ids, id)
		}
		return s.commit(root, base, target)
	})
	if err != nil {
		t.Fatal(err)
	}

	for _, all := range []bool{false, true} {
		data, err := s.GitStatus(ctx, workspace, nil, all, false)
		if err != nil {
			t.Fatalf("workspace status (all=%t): %v", all, err)
		}
		rows := data["repositories"].([]gitclient.Status)
		totals := data["totals"].(map[string]any)
		if len(rows) != 129 || totals["knownCount"] != 1 || totals["unknownCount"] != 128 {
			t.Fatalf("workspace status returned %d rows with totals %v", len(rows), totals)
		}
		for _, row := range rows {
			if row.RepositoryID != tracked && (row.State != "unavailable" || row.Incoming != nil || row.Outgoing != nil) {
				t.Fatalf("unbound repository has a computed status: %+v", row)
			}
		}
	}

	_, err = s.GitStatus(ctx, workspace, ids, false, false)
	requireCode(t, err, "INVALID_ARGUMENT")
	_, err = s.GitPrepare(ctx, change("repo.fetch", workspace, map[string]any{"all": true}), false)
	requireCode(t, err, "INVALID_ARGUMENT")
}

func TestGitFetchWithSameNamedBranchAndTag(t *testing.T) {
	s, root, workspace, id := gitWorkspace(t)
	gitFixture(t, filepath.Join(root, "project"), "tag", "main")
	ctx := context.Background()
	plan, err := s.GitPrepare(ctx, change("repo.fetch", workspace, map[string]any{"repositoryIds": []string{id}}), true)
	if err != nil {
		t.Fatal(err)
	}
	target := plan.Targets[0]
	if target.Error != nil || target.Status.Branch == nil || *target.Status.Branch != "main" || target.Status.Remote != "origin" {
		t.Fatalf("wanted configured main branch, got %+v (error %+v)", target.Status, target.Error)
	}
	batch, err := s.GitApply(ctx, plan, domain.ID("req"), domain.Hash("fetch"))
	if err != nil || batch.State != "succeeded" {
		t.Fatalf("fetch: %s %v", batch.State, err)
	}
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
	t.Run("refresh after fetch observes local status once", func(t *testing.T) {
		previousClient := s.Git
		run := s.gitClient().Run
		t.Cleanup(func() { s.Git = previousClient })
		calls := 0
		s.Git = &gitclient.Client{Run: func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
			calls++
			return run(ctx, tool, dir, args...)
		}}

		data, err := s.GitStatus(ctx, ws, []string{id}, false, false)
		if err != nil {
			t.Fatal(err)
		}
		rows := data["repositories"].([]gitclient.Status)
		if len(rows) != 1 || rows[0].State != "fresh" || rows[0].FetchedAt == nil ||
			b.Items[0].Status.FetchedAt == nil || *rows[0].FetchedAt != *b.Items[0].Status.FetchedAt {
			t.Fatalf("refresh lost the previous fetch evidence: %+v", rows)
		}
		if calls != 7 {
			t.Fatalf("status refresh ran %d Git subprocesses, want 7", calls)
		}
	})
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
	// The worker results were saved, but the process stopped before finalizing the batch.
	if _, e = s.updateGit(ctx, b.ID, func(v *GitBatch) error {
		v.State = "running"
		v.Finished = nil
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	retry, e := s.GitRetry(ctx, b.ID, []string{failed}, domain.ID("req"), domain.Hash("selective"), true)
	if e != nil || len(retry.Targets) != 1 || retry.Targets[0].Repository.ID != failed {
		t.Fatalf("retry should select only the failed item, got %d targets: %v", len(retry.Targets), e)
	}
	var recorded GitBatch
	e = s.locked(ctx, false, func(root *os.Root) error {
		var err error
		recorded, err = s.readGitBatch(root, b.ID)
		return err
	})
	if e != nil || recorded.State != "partially-succeeded" || recorded.Finished == nil {
		t.Fatalf("recovered batch state=%s finished=%v: %v", recorded.State, recorded.Finished, e)
	}
}

func TestGitBatchOutcomeKeepsUnrecordedItemsInterrupted(t *testing.T) {
	for _, state := range []string{"pending", "running", "interrupted"} {
		items := []GitItem{{State: "succeeded"}, {State: state}}
		if got := gitBatchOutcome(items); got != "interrupted" {
			t.Errorf("successful item with %s item: got %s, want interrupted", state, got)
		}
	}
}

func TestGitStatusKeepsObservedDetachedWorktree(t *testing.T) {
	ctx := context.Background()
	s, root, workspace, id := gitWorkspace(t)
	readStatus := func() gitclient.Status {
		t.Helper()
		result, err := s.GitStatus(ctx, workspace, []string{id}, false, false)
		if err != nil {
			t.Fatal(err)
		}
		return result["repositories"].([]gitclient.Status)[0]
	}
	before := readStatus()
	if before.Branch == nil || before.Dirty || before.Outgoing == nil {
		t.Fatal(before)
	}
	dir := filepath.Join(root, "project")
	gitFixture(t, dir, "checkout", "--detach")
	gitFixture(t, dir, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--allow-empty", "-m", "detached commit")
	if err := os.WriteFile(filepath.Join(dir, "draft.txt"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	current := readStatus()
	if current.Branch != nil || current.Head != gitFixture(t, dir, "rev-parse", "HEAD") || !current.Dirty || current.Incoming != nil || current.Outgoing != nil || current.Error == nil || current.Error.Code != "GIT_DETACHED_HEAD" {
		t.Fatalf("unexpected detached status: %+v", current)
	}
}

func TestGitStatusDoesNotOverwriteConcurrentFetch(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, root, workspace, repo := gitWorkspace(t)
	project := filepath.Join(root, "project")
	remote := gitFixture(t, project, "remote", "get-url", "origin")
	seed := filepath.Join(t.TempDir(), "seed")
	gitFixture(t, root, "clone", remote, seed)
	gitFixture(t, seed, "config", "user.name", "Fixture")
	gitFixture(t, seed, "config", "user.email", "fixture@example.invalid")
	gitFixture(t, seed, "commit", "--allow-empty", "-m", "One incoming commit")
	gitFixture(t, seed, "push")
	p, err := s.GitPrepare(ctx, change("repo.fetch", workspace, map[string]any{"repositoryIds": []string{repo}}), true)
	if err != nil {
		t.Fatal(err)
	}

	observed, release := make(chan struct{}), make(chan struct{})
	var first syncatomic.Bool
	s.Git = &gitclient.Client{Run: func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
		raw, err := gitclient.Execute(ctx, tool, dir, args...)
		if err == nil && slices.Contains(args, "rev-list") && first.CompareAndSwap(false, true) {
			close(observed)
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return raw, err
	}}
	type statusResult struct {
		data map[string]any
		err  error
	}
	done := make(chan statusResult, 1)
	go func() {
		data, err := s.GitStatus(ctx, workspace, []string{repo}, false, false)
		done <- statusResult{data, err}
	}()
	select {
	case <-observed:
	case <-ctx.Done():
		t.Fatal("the refresh did not reach its Git count observation")
	}
	batch, err := s.GitApply(ctx, p, domain.ID("req"), domain.Hash("concurrent fetch"))
	if err != nil || batch.State != "succeeded" {
		t.Fatalf("concurrent fetch did not complete: state=%s err=%v", batch.State, err)
	}
	fetched := batch.Items[0].Status
	if fetched == nil || fetched.Incoming == nil || *fetched.Incoming != 1 || fetched.FetchedAt == nil {
		t.Fatalf("fetch did not observe the incoming commit: %+v", fetched)
	}
	cachePath := filepath.Join(s.Directory, "git-status", repo+".json")
	stamp := time.Date(2000, time.January, 1, 0, 0, 0, 0, time.UTC)
	if err := os.Chtimes(cachePath, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	close(release)
	var live statusResult
	select {
	case live = <-done:
	case <-ctx.Done():
		t.Fatal("the refresh did not finish after the fetch")
	}
	cached, err := s.GitStatus(ctx, workspace, []string{repo}, false, true)
	if live.err != nil || err != nil {
		t.Fatalf("status lookup failed: live=%v cached=%v", live.err, err)
	}
	for _, data := range []map[string]any{live.data, cached} {
		status := data["repositories"].([]gitclient.Status)[0]
		if status.Incoming == nil || *status.Incoming != 1 || status.FetchedAt == nil || *status.FetchedAt != *fetched.FetchedAt {
			t.Errorf("older local observation replaced the fetch result: incomingKnown=%v fetchedAt=%v",
				data["totals"].(map[string]any)["incomingKnown"], status.FetchedAt)
		}
	}
	if info, err := os.Stat(cachePath); err != nil || !info.ModTime().Equal(stamp) {
		t.Fatalf("the losing refresh rewrote the cache: %v", err)
	}
}

func TestGitOperationReadsPreserveUnchangedJournals(t *testing.T) {
	ctx := context.Background()
	s, _, workspace, repo := gitWorkspace(t)
	stamp := time.Date(2000, time.January, 1, 0, 0, 0, 0, time.UTC)
	journals := make(map[string]string, 3)
	for range 3 {
		p, err := s.GitPrepare(ctx, change("repo.fetch", workspace, map[string]any{"repositoryIds": []string{repo}}), true)
		if err != nil {
			t.Fatal(err)
		}
		batch, err := s.GitApply(ctx, p, domain.ID("req"), domain.Hash(p.Plan.ID))
		if err != nil || batch.State != "succeeded" {
			t.Fatalf("fixture fetch did not complete: state=%s err=%v", batch.State, err)
		}
		name := filepath.Join(s.Directory, "git-operations", batch.ID+".json")
		if err := os.Chtimes(name, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		journals[batch.ID] = name
	}
	checkUnchanged := func(t *testing.T) {
		t.Helper()
		var rewritten int
		for _, name := range journals {
			info, err := os.Stat(name)
			if err != nil {
				t.Fatal(err)
			}
			if !info.ModTime().Equal(stamp) {
				rewritten++
			}
		}
		if rewritten != 0 {
			t.Errorf("read rewrote %d of %d settled journals", rewritten, len(journals))
		}
	}
	t.Run("list", func(t *testing.T) {
		rows, err := s.GitOperations(ctx, "", "list")
		if err != nil || len(rows) != len(journals) {
			t.Fatalf("unexpected history size %d: %v", len(rows), err)
		}
		checkUnchanged(t)
	})
	for _, name := range journals {
		if err := os.Chtimes(name, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	t.Run("show", func(t *testing.T) {
		for id := range journals {
			rows, err := s.GitOperations(ctx, id, "show")
			if err != nil || len(rows) != 1 || rows[0].ID != id {
				t.Fatalf("history did not return %s: %v", id, err)
			}
		}
		checkUnchanged(t)
	})
}

func TestGitPreviewReleasesStoreLockAndRechecksRevisions(t *testing.T) {
	s, _, ws, id := gitWorkspace(t)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	started, release := make(chan struct{}), make(chan struct{})
	var first syncatomic.Bool
	s.Git = &gitclient.Client{Run: func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
		if slices.Contains(args, "status") && first.CompareAndSwap(false, true) {
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return gitclient.Execute(ctx, tool, dir, args...)
	}}
	done := make(chan error, 1)
	go func() {
		_, err := s.GitPrepare(ctx, change("repo.fetch", ws, map[string]any{"repositoryIds": []string{id}}), true)
		done <- err
	}()
	select {
	case <-started:
	case <-ctx.Done():
		t.Fatal("the preview did not reach its Git status check")
	}
	writeCtx, finish := context.WithTimeout(ctx, 3*time.Second)
	defer finish()
	if _, err := s.Execute(writeCtx, change("category.add", ws, map[string]any{"name": "Concurrent", "parentId": nil})); err != nil {
		t.Fatalf("the preview blocked another write: %v", err)
	}
	close(release)
	select {
	case err := <-done:
		requireCode(t, err, "PLAN_STALE")
	case <-ctx.Done():
		t.Fatal("the preview did not return")
	}
}

func TestGitLeaseCancellationAndNoGlobalNetworkLock(t *testing.T) {
	s, _, ws, id := gitWorkspace(t)
	ctx := t.Context()
	p, e := s.GitPrepare(ctx, change("repo.fetch", ws, map[string]any{"repositoryIds": []string{id}}), true)
	if e != nil {
		t.Fatal(e)
	}
	overlap, e := s.GitPrepare(ctx, change("repo.fetch", ws, map[string]any{"repositoryIds": []string{id}}), true)
	if e != nil {
		t.Fatal(e)
	}
	started, stopped := make(chan struct{}), make(chan struct{})
	var calls syncatomic.Int32
	s.Git = &gitclient.Client{Run: func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
		for _, arg := range args {
			if arg == "fetch" {
				calls.Add(1)
				close(started)
				<-ctx.Done()
				close(stopped)
				return nil, domain.Fail("CANCELLED", "Fixture cancelled.")
			}
		}
		return gitclient.Execute(ctx, tool, dir, args...)
	}}
	type outcome struct {
		batch GitBatch
		err   error
	}
	done := make(chan outcome, 1)
	go func() {
		b, e := s.GitApply(ctx, p, domain.ID("req"), domain.Hash("run"))
		done <- outcome{b, e}
	}()
	select {
	case <-started:
	// Admission runs multiple Git probes before the blocked transport starts.
	case <-time.After(20 * time.Second):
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
	// A busy store can delay reading the cancellation flag past a lock timeout.
	// The worker must remain running until a cancellation is actually recorded.
	e = s.locked(ctx, false, func(*os.Root) error {
		select {
		case <-stopped:
			t.Error("lock contention cancelled the Git worker")
		case <-time.After(5500 * time.Millisecond):
		}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = s.GitOperations(ctx, batches[0].ID, "cancel"); e != nil {
		t.Fatal(e)
	}
	select {
	case result := <-done:
		if result.err != nil || result.batch.State != "cancelled" {
			t.Fatalf("expected cancellation, got %s: %v", result.batch.State, result.err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancellation did not stop Git")
	}
	if calls.Load() != 1 {
		t.Fatal("duplicate Git call")
	}
}
func TestGitPullPushStaySuccessfulWhenStatusRefreshFails(t *testing.T) {
	for _, tc := range []struct{ verb, statusError string }{
		{"pull", "GIT_FAILED"},
		{"push", "CANCELLED"},
	} {
		t.Run(tc.verb, func(t *testing.T) {
			ctx := context.Background()
			s, root, workspace, repo := gitWorkspace(t)
			project := filepath.Join(root, "project")
			remote := gitFixture(t, project, "remote", "get-url", "origin")
			source, destination := project, remote
			if tc.verb == "pull" {
				source, destination = filepath.Join(t.TempDir(), "source"), project
				gitFixture(t, root, "clone", remote, source)
				gitFixture(t, source, "config", "user.name", "Fixture")
				gitFixture(t, source, "config", "user.email", "fixture@example.invalid")
			}
			if err := os.WriteFile(filepath.Join(source, "new-file"), []byte("new commit"), 0600); err != nil {
				t.Fatal(err)
			}
			gitFixture(t, source, "add", "new-file")
			gitFixture(t, source, "commit", "-m", "new commit")
			wantHead := gitFixture(t, source, "rev-parse", "HEAD")
			if tc.verb == "pull" {
				gitFixture(t, source, "push")
			}
			p, err := s.GitPrepare(ctx, change("repo."+tc.verb, workspace, map[string]any{"repositoryIds": []string{repo}}), true)
			if err != nil {
				t.Fatal(err)
			}
			var completed, refreshFailures syncatomic.Int32
			s.Git = &gitclient.Client{Run: func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
				if completed.Load() != 0 && slices.Contains(args, "rev-parse") {
					refreshFailures.Add(1)
					return nil, domain.Fail(tc.statusError, "Fixture status refresh error.")
				}
				out, err := gitclient.Execute(ctx, tool, dir, args...)
				if err == nil && slices.Contains(args, tc.verb) {
					completed.Add(1)
				}
				return out, err
			}}

			batch, err := s.GitApply(ctx, p, domain.ID("req"), domain.Hash(tc.verb))
			if err != nil || completed.Load() != 1 || refreshFailures.Load() != 1 {
				t.Fatalf("Git effect count=%d, status failure count=%d: %v", completed.Load(), refreshFailures.Load(), err)
			}
			if got := gitFixture(t, destination, "rev-parse", "HEAD"); got != wantHead {
				t.Fatalf("destination HEAD=%s, want %s", got, wantHead)
			}
			if batch.State != "succeeded" || len(batch.Items) != 1 || batch.Items[0].State != "succeeded" || batch.Items[0].Error != nil {
				t.Fatalf("completed Git command recorded as %s", batch.State)
			}
			status := batch.Items[0].Status
			if status == nil || status.State != "unavailable" || status.Error == nil || status.Error.Code != tc.statusError ||
				status.Incoming != nil || status.Outgoing != nil || status.FetchedAt == nil {
				t.Fatalf("expected unavailable status with the refresh error and fetch evidence: %+v", status)
			}
			_, err = s.GitRetry(ctx, batch.ID, []string{repo}, domain.ID("req"), domain.Hash("retry"), false)
			requireCode(t, err, "INVALID_ARGUMENT")
		})
	}
}

func TestGitPushKeepsItsOutcomeWhenStatusCacheCannotBeWritten(t *testing.T) {
	ctx := context.Background()
	s, root, workspace, repo := gitWorkspace(t)
	project := filepath.Join(root, "project")
	remote := gitFixture(t, project, "remote", "get-url", "origin")
	gitFixture(t, project, "commit", "--allow-empty", "-m", "send this commit")
	wantHead := gitFixture(t, project, "rev-parse", "HEAD")
	plan, err := s.GitPrepare(ctx, change("repo.push", workspace, map[string]any{"repositoryIds": []string{repo}}), true)
	if err != nil {
		t.Fatal(err)
	}
	s.Git = &gitclient.Client{Run: func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
		out, err := gitclient.Execute(ctx, tool, dir, args...)
		if err == nil && slices.Contains(args, "push") {
			// Block the cache write after Git succeeds and after plan validation.
			err = os.MkdirAll(filepath.Join(s.Directory, "git-status", repo+".json"), 0700)
		}
		return out, err
	}}
	batch, err := s.GitApply(ctx, plan, domain.ID("req"), domain.Hash("push with cache failure"))
	if err != nil {
		t.Fatal(err)
	}
	if head := gitFixture(t, remote, "rev-parse", "HEAD"); head != wantHead {
		t.Fatalf("remote HEAD=%s, want %s", head, wantHead)
	}
	item := batch.Items[0]
	if batch.State != "succeeded" || item.State != "succeeded" || item.Error != nil {
		t.Fatalf("the completed push carried a Git operation error (batch=%s, item=%s): %+v", batch.State, item.State, item.Error)
	}
	if item.Status == nil || item.Status.Head != wantHead || item.Status.Error == nil || item.Status.Error.Code != "IO_FAILED" {
		t.Fatalf("expected the fresh observation with a cache-write diagnostic: %+v", item.Status)
	}
	_, err = s.GitRetry(ctx, batch.ID, []string{repo}, domain.ID("req"), domain.Hash("retry"), false)
	requireCode(t, err, "INVALID_ARGUMENT")
}

func TestGitCancelPreservesTerminalBatch(t *testing.T) {
	ctx := context.Background()
	s, root, workspace, _ := gitWorkspace(t)
	remote := gitFixture(t, filepath.Join(root, "project"), "remote", "get-url", "origin")
	gitFixture(t, root, "clone", remote, "second")
	_, err := s.Execute(ctx, change("repo.add", workspace, map[string]any{"relativePath": "second", "categoryId": nil}))
	if err != nil {
		t.Fatal(err)
	}
	p, err := s.GitPrepare(ctx, change("repo.fetch", workspace, map[string]any{"all": true}), true)
	if err != nil {
		t.Fatal(err)
	}
	started := time.Now().UTC().Add(-time.Minute)
	finished := started.Add(time.Second).Format(time.RFC3339Nano)
	for _, tc := range []struct {
		state, firstItem, secondItem string
	}{
		{"succeeded", "succeeded", "succeeded"},
		{"failed", "failed", "failed"},
		{"partially-succeeded", "succeeded", "failed"},
		{"cancelled", "cancelled", "cancelled"},
	} {
		t.Run(tc.state, func(t *testing.T) {
			want := GitBatch{
				Format: "warigari.git-batch", Version: 1, ID: domain.ID("op"), DeviceID: p.Plan.DeviceID,
				Plan: p, RequestID: domain.ID("req"), Digest: domain.Hash(tc.state),
				State: tc.state, Started: started.Format(time.RFC3339Nano), Finished: &finished,
				Cancel: tc.state == "cancelled",
				Items: []GitItem{
					{EntityID: p.Targets[0].Repository.ID, State: tc.firstItem},
					{EntityID: p.Targets[1].Repository.ID, State: tc.secondItem},
				},
			}
			if err := s.locked(ctx, true, func(root *os.Root) error { return s.saveGit(root, want) }); err != nil {
				t.Fatal(err)
			}
			journal := filepath.Join(s.Directory, "git-operations", want.ID+".json")
			before, err := os.ReadFile(journal)
			if err != nil {
				t.Fatal(err)
			}
			for range 2 {
				rows, err := s.GitOperations(ctx, want.ID, "cancel")
				if err != nil || len(rows) != 1 {
					t.Fatal(rows, err)
				}
				got := rows[0]
				if domain.Hash(got) != domain.Hash(want) {
					t.Fatalf("cancelling %s returned %s (original finish %s, returned finish %v)", want.State, got.State, finished, got.Finished)
				}
			}
			after, err := os.ReadFile(journal)
			if err != nil || string(after) != string(before) {
				t.Fatalf("cancellation changed the terminal journal: %v", err)
			}
		})
	}
}

func TestGitBatchAdmissionHonorsRecordedState(t *testing.T) {
	for _, name := range []string{"reapply abandoned plan", "cancel idle batch", "cancel leased batch"} {
		t.Run(name, func(t *testing.T) {
			ctx := context.Background()
			s, _, workspace, repo := gitWorkspace(t)
			p, err := s.GitPrepare(ctx, change("repo.fetch", workspace, map[string]any{"repositoryIds": []string{repo}}), true)
			if err != nil {
				t.Fatal(err)
			}
			pending := GitBatch{
				Format: "warigari.git-batch", Version: 1, ID: domain.ID("op"), DeviceID: p.Plan.DeviceID,
				Plan: p, RequestID: domain.ID("req"), Digest: domain.Hash(name),
				State: "running", Started: time.Now().UTC().Format(time.RFC3339Nano),
				Items: []GitItem{{EntityID: repo, State: "pending"}},
			}
			if err = s.locked(ctx, true, func(root *os.Root) error { return s.saveGit(root, pending) }); err != nil {
				t.Fatal(err)
			}
			want := pending
			switch name {
			case "cancel idle batch":
				rows, err := s.GitOperations(ctx, pending.ID, "cancel")
				if err != nil || len(rows) != 1 || rows[0].State != "cancelled" {
					t.Fatalf("cancel did not stop the durable batch: %v", err)
				}
				want = rows[0]
			case "cancel leased batch":
				// A cancellation recorded while the owner holds the lease sets the flag first.
				if _, err := s.updateGit(ctx, pending.ID, func(b *GitBatch) error {
					b.Cancel = true
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			}
			var fetches syncatomic.Int32
			s.Git = &gitclient.Client{Run: func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
				for _, arg := range args {
					if arg == "fetch" {
						fetches.Add(1)
						break
					}
				}
				return gitclient.Execute(ctx, tool, dir, args...)
			}}
			var got GitBatch
			if name == "reapply abandoned plan" {
				got, err = s.GitApply(ctx, p, domain.ID("req"), domain.Hash("reapply"))
			} else {
				got, err = s.runGitBatch(ctx, pending)
			}
			if name == "cancel leased batch" {
				if err != nil || !got.Cancel || got.State != "cancelled" || got.Items[0].State != "cancelled" || fetches.Load() != 0 {
					t.Fatalf("expected a cancelled item with no fetch; got state=%s fetches=%d err=%v", got.State, fetches.Load(), err)
				}
				return
			}
			if err != nil || domain.Hash(got) != domain.Hash(want) || fetches.Load() != 0 {
				t.Fatalf("expected recorded state %s with no fetch; got state=%s fetches=%d err=%v", want.State, got.State, fetches.Load(), err)
			}
		})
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
func TestCloneKeepsPublishedOutcomeWhenStatusCacheCannotBeWritten(t *testing.T) {
	ctx := t.Context()
	s, root, workspace, _ := gitWorkspace(t)
	project := filepath.Join(root, "project")
	remote := gitFixture(t, project, "remote", "get-url", "origin")
	wantHead := gitFixture(t, project, "rev-parse", "HEAD")
	plan, err := s.GitPrepare(ctx, change("repo.clone", workspace, map[string]any{
		"github": "developer/fixture", "directoryName": "cloned", "categoryId": nil,
	}), true)
	if err != nil || len(plan.Targets) != 1 {
		t.Fatalf("clone plan: %+v, %v", plan.Targets, err)
	}
	id := plan.Targets[0].Repository.ID
	const url = "https://github.com/developer/fixture.git"
	var clones syncatomic.Int32
	s.Git = &gitclient.Client{Run: func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
		if tool != "git" {
			return nil, fmt.Errorf("unexpected tool in the local clone fixture: %s", tool)
		}
		if !slices.Contains(args, "clone") {
			return gitclient.Execute(ctx, tool, dir, args...)
		}
		origin := slices.Index(args, url)
		if origin < 0 {
			return nil, fmt.Errorf("unexpected clone origin in the local fixture")
		}
		args = slices.Clone(args)
		args[origin] = remote
		if _, err := gitclient.Execute(ctx, tool, dir, args...); err != nil {
			return nil, err
		}
		if _, err := gitclient.Execute(ctx, tool, dir, "-c", "core.longpaths=true", "remote", "set-url", "origin", url); err != nil {
			return nil, err
		}
		clones.Add(1)
		// Only the later status cache write is blocked.
		return nil, os.MkdirAll(filepath.Join(s.Directory, "git-status", id+".json"), 0700)
	}}
	batch, err := s.GitApply(ctx, plan, domain.ID("req"), domain.Hash("clone with cache failure"))
	if err != nil || batch.ID == "" {
		t.Fatalf("clone apply: %s, %v", batch.State, err)
	}
	reopened, err := New(s.Directory, s.Validator)
	if err != nil {
		t.Fatal(err)
	}
	reopened.Git = s.Git
	operations, err := reopened.GitOperations(ctx, batch.ID, "show")
	if err != nil || len(operations) != 1 || operations[0].State != "succeeded" || len(operations[0].Items) != 1 {
		t.Fatalf("expected a durable successful clone: %+v, %v", operations, err)
	}
	item := operations[0].Items[0]
	if item.State != "succeeded" || !item.Published || item.Error != nil || item.Status == nil ||
		item.Status.Head != wantHead || item.Status.Error == nil || item.Status.Error.Code != "IO_FAILED" {
		t.Fatalf("published clone lost its observation or carried an operation failure: %+v", item)
	}
	view, err := reopened.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, local := view.Snapshot.Find(workspace)
	if local == nil || binding(local, id) == nil || binding(local, id).ActualPath != "cloned" {
		t.Fatal("the clone binding did not survive reopening the store")
	}
	if content, err := os.ReadFile(filepath.Join(root, "cloned", "file")); err != nil || string(content) != "preserve" {
		t.Fatalf("the published checkout did not preserve its files: %q, %v", content, err)
	}
	_, err = reopened.GitRetry(ctx, batch.ID, []string{id}, domain.ID("req"), domain.Hash("retry"), false)
	requireCode(t, err, "INVALID_ARGUMENT")
	if clones.Load() != 1 {
		t.Fatalf("the successful clone was replayed: %d clone calls", clones.Load())
	}
}

func TestCloneDoesNotPublishAfterRecordedCancellation(t *testing.T) {
	ctx := context.Background()
	s, root, workspace, _ := gitWorkspace(t)
	remote := gitFixture(t, filepath.Join(root, "project"), "remote", "get-url", "origin")
	const remoteURL = "https://github.com/developer/fixture.git"
	request := domain.ID("req")
	var stage string
	s.Git = &gitclient.Client{Run: func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
		if !slices.Contains(args, "clone") {
			return gitclient.Execute(ctx, tool, dir, args...)
		}
		localArgs := append([]string{}, args...)
		for i, arg := range localArgs {
			if arg == remoteURL {
				localArgs[i] = remote
			}
		}
		raw, err := gitclient.Execute(ctx, tool, dir, localArgs...)
		if err != nil {
			return nil, err
		}
		gitFixture(t, dir, "remote", "set-url", "origin", remoteURL)

		batches, err := s.GitOperations(ctx, "", "list")
		if err != nil {
			return nil, err
		}
		for _, batch := range batches {
			if batch.RequestID == request {
				stopped, err := s.GitOperations(ctx, batch.ID, "cancel")
				if err != nil {
					return nil, err
				}
				if len(stopped) != 1 || !stopped[0].Cancel || stopped[0].State != "running" {
					return nil, fmt.Errorf("the running clone did not record cancellation")
				}
				stage = dir
				select {
				case <-ctx.Done():
					return raw, nil
				case <-time.After(5 * time.Second):
					return nil, fmt.Errorf("the recorded cancellation did not reach the clone worker")
				}
			}
		}
		return nil, fmt.Errorf("the clone journal was not found")
	}}
	plan, err := s.GitPrepare(ctx, change("repo.clone", workspace, map[string]any{
		"github": "developer/fixture", "directoryName": "stopped-clone", "categoryId": nil,
	}), true)
	if err != nil {
		t.Fatal(err)
	}
	batch, err := s.GitApply(ctx, plan, request, domain.Hash("stop after clone transport"))
	if err != nil || stage == "" || batch.State != "cancelled" || len(batch.Items) != 1 || batch.Items[0].Published {
		reportCloneFailure(t, batch)
		t.Fatalf("cancelled clone published after transport: state=%s items=%+v err=%v", batch.State, batch.Items, err)
	}
	if _, err := os.Stat(filepath.Join(root, "stopped-clone")); !os.IsNotExist(err) {
		t.Fatalf("cancelled clone left a destination: %v", err)
	}
	if raw, err := os.ReadFile(filepath.Join(stage, "file")); err != nil || string(raw) != "preserve" {
		t.Fatalf("cancelled clone did not preserve the staged files: %v", err)
	}
	view, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, local := view.Snapshot.Find(workspace)
	if binding(local, plan.Targets[0].Repository.ID) != nil {
		t.Fatal("cancelled clone created a repository binding")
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
	var recorded GitBatch
	e = s.locked(ctx, false, func(root *os.Root) error {
		var err error
		recorded, err = s.readGitBatch(root, b.ID)
		return err
	})
	if e != nil || recorded.State != "succeeded" || !recorded.Items[0].Published {
		t.Fatal("clone reconciliation was not saved", e)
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
	changed, err := (&Store{}).reconcileClone(nil, &batch)
	if err != nil {
		t.Fatal(err)
	}
	if changed || batch.Items[0].Published {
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
