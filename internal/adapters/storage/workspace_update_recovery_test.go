package storage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"warigari/internal/adapters/gitclient"
	"warigari/internal/domain"
)

func TestWorkspaceUpdateRetryAndCheckpointRecovery(t *testing.T) {
	ctx := t.Context()
	s, ws, ids := updateCheckouts(t, 2)
	v, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, local := v.Snapshot.Find(ws)
	failedDir := filepath.Join(local.Root, "project")
	otherDir := filepath.Join(local.Root, "project-01")
	remote := gitFixture(t, failedDir, "remote", "get-url", "origin")
	author := t.TempDir()
	gitFixture(t, local.Root, "clone", remote, author)
	publish := func() string {
		gitFixture(t, author, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--allow-empty", "-m", "next")
		gitFixture(t, author, "push", "origin", "main")
		return gitFixture(t, author, "rev-parse", "HEAD")
	}
	initial := gitFixture(t, failedDir, "rev-parse", "HEAD")
	first := publish()
	plan, err := s.PrepareWorkspaceUpdateWithConcurrency(ctx, ws, true, 1)
	if err != nil || plan.State != "planned" {
		t.Fatal(plan, err)
	}
	_, err = s.RetryFailedUpdate(ctx, ws, plan.ID)
	requireCode(t, err, "PLAN_BLOCKED")
	original, err := s.loadUpdate(ctx, ws, plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	s.Git = &gitclient.Client{Run: func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
		if filepath.Base(dir) == "project" && slices.Contains(args, "pull") {
			return nil, domain.Fail("GIT_FAILED", "Simulated failed pull.")
		}
		return gitclient.Execute(ctx, tool, dir, args...)
	}}
	result, err := s.WorkspaceUpdateResult(ctx, ws, plan.ID, true)
	if err != nil || result.State != "complete" || len(result.Operations) != 2 {
		t.Fatal(result, err)
	}
	if gitFixture(t, otherDir, "rev-parse", "HEAD") != first || gitFixture(t, failedDir, "rev-parse", "HEAD") != initial {
		t.Fatal("unexpected partial update")
	}
	// Simulate losing the outer checkpoint after the Git journal was finalized.
	if err = s.saveUpdate(ctx, original); err != nil {
		t.Fatal(err)
	}
	s.Git = &gitclient.Client{Run: func(context.Context, string, string, ...string) ([]byte, error) {
		t.Error("recovering a recorded result must not run Git")
		return nil, domain.Fail("GIT_FAILED", "Unexpected replay.")
	}}
	// Item outcomes can reach disk before the pull batch is finalized.
	pullID := gitOperationID(original.Groups[0].PlanID)
	var finalized GitBatch
	if err := s.locked(ctx, false, func(root *os.Root) error {
		var err error
		finalized, err = s.readGitBatchFile(root, pullID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if finalized.State != "partially-succeeded" || finalized.Finished == nil {
		t.Fatalf("expected a finalized partial pull, got %s", finalized.State)
	}
	savePull := func(t *testing.T, batch GitBatch) {
		t.Helper()
		if err := s.locked(ctx, true, func(root *os.Root) error {
			return s.saveGit(root, batch)
		}); err != nil {
			t.Fatal(err)
		}
	}
	for _, scenario := range []string{"before finalization", "missing finish time", "interrupted item", "inconsistent outcome"} {
		t.Run(scenario, func(t *testing.T) {
			batch := domain.Clone(finalized)
			switch scenario {
			case "before finalization":
				batch.State, batch.Finished = "running", nil
			case "missing finish time":
				batch.Finished = nil
			case "interrupted item":
				batch.Items[0].State = "interrupted"
				batch.State = "interrupted"
			case "inconsistent outcome":
				batch.State = "succeeded"
			}
			savePull(t, batch)
			for _, apply := range []bool{false, true} {
				_, err := s.WorkspaceUpdateResult(ctx, ws, plan.ID, apply)
				requireCode(t, err, "STATE_LOCKED")
				saved, err := s.loadUpdate(ctx, ws, plan.ID)
				if err != nil || domain.Hash(saved) != domain.Hash(original) {
					t.Fatalf("apply=%t advanced the checkpoint: %+v %v", apply, saved, err)
				}
			}
		})
	}
	savePull(t, finalized)
	mismatch := domain.Clone(original)
	mismatch.Groups[0].Fingerprint = domain.Hash("unrelated")
	if err = s.saveUpdate(ctx, mismatch); err != nil {
		t.Fatal(err)
	}
	_, err = s.WorkspaceUpdateResult(ctx, ws, plan.ID, true)
	requireCode(t, err, "SCHEMA_INVALID")
	if err = s.saveUpdate(ctx, original); err != nil {
		t.Fatal(err)
	}
	latest, err := s.LatestWorkspaceUpdate(ctx, ws)
	if err != nil || domain.Hash(latest) != domain.Hash(result) {
		t.Fatalf("latest: %+v %v", latest, err)
	}
	replay, err := s.WorkspaceUpdateResult(ctx, ws, plan.ID, true)
	if err != nil || domain.Hash(replay) != domain.Hash(result) {
		t.Fatal(replay, err)
	}
	_, err = s.LatestWorkspaceUpdate(ctx, domain.ID("ws"))
	requireCode(t, err, "RESOURCE_NOT_FOUND")
	_, err = s.RetryFailedUpdate(ctx, domain.ID("ws"), plan.ID)
	requireCode(t, err, "RESOURCE_NOT_FOUND")
	// A changed worktree is held, even if the original failure was a pull.
	draft := filepath.Join(failedDir, "draft.txt")
	if err = os.WriteFile(draft, []byte("local"), 0600); err != nil {
		t.Fatal(err)
	}
	s.Git = gitclient.New()
	held, err := s.RetryFailedUpdate(ctx, ws, plan.ID)
	if err != nil || len(held.Projects) != 1 || held.Projects[0].State != "dirty" || held.State != "complete" {
		t.Fatal(held, err)
	}
	if raw, err := os.ReadFile(draft); err != nil || string(raw) != "local" {
		t.Fatal("draft changed", err)
	}
	if err = os.Remove(draft); err != nil {
		t.Fatal(err)
	}
	second := publish()
	s.Git = &gitclient.Client{Run: func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
		if filepath.Base(dir) == "project-01" {
			t.Error("successful project was retried")
		}
		return gitclient.Execute(ctx, tool, dir, args...)
	}}
	retry, err := s.RetryFailedUpdate(ctx, ws, plan.ID)
	if err != nil || retry.ID == plan.ID || retry.RetryOf != plan.ID || retry.Concurrency != 1 || len(retry.Projects) != 1 || retry.Projects[0].Target != second || retry.Projects[0].Path != "project" || !slices.Contains(ids, retry.Projects[0].ID) {
		t.Fatal(retry, err)
	}
	if gitFixture(t, failedDir, "rev-parse", "HEAD") != initial {
		t.Fatal("retry moved HEAD without approval")
	}
	done, err := s.WorkspaceUpdateResult(ctx, ws, retry.ID, true)
	if err != nil || done.Projects[0].State != "updated" || gitFixture(t, failedDir, "rev-parse", "HEAD") != second || gitFixture(t, otherDir, "rev-parse", "HEAD") != first {
		t.Fatal(done, err)
	}
	_, err = s.RetryFailedUpdate(ctx, ws, retry.ID)
	requireCode(t, err, "INVALID_ARGUMENT")
	prior, err := s.WorkspaceUpdateResult(ctx, ws, plan.ID, false)
	if err != nil || domain.Hash(prior) != domain.Hash(result) {
		t.Fatal("original report changed", err)
	}
}

// Read the latest local checkpoint, including reports created by another
// browser or the CLI. File times order reports but never authorize execution.
func (s *Store) referenceLatestUpdate(ctx context.Context, ws string) (WorkspaceUpdate, error) {
	type candidate struct {
		id       string
		modified time.Time
	}
	var candidates []candidate
	err := s.locked(ctx, false, func(root *os.Root) error {
		if root == nil {
			return nil
		}
		entries, err := list(root, "workspace-updates")
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		for _, entry := range entries {
			id, ok := strings.CutSuffix(entry.Name(), ".json")
			if !ok || !updateID.MatchString(id) {
				continue
			}
			info, err := root.Lstat("workspace-updates/" + entry.Name())
			if err != nil {
				return err
			}
			if !info.Mode().IsRegular() {
				return domain.Fail("IO_FAILED", "Invalid workspace update file.")
			}
			candidates = append(candidates, candidate{id, info.ModTime()})
		}
		return nil
	})
	if err != nil {
		return WorkspaceUpdate{}, err
	}
	slices.SortFunc(candidates, func(a, b candidate) int {
		if diff := b.modified.Compare(a.modified); diff != 0 {
			return diff
		}
		return strings.Compare(b.id, a.id)
	})
	for _, entry := range candidates {
		r, err := s.WorkspaceUpdateResult(ctx, ws, entry.id, false)
		if err == nil {
			return r, nil
		}
		if gitProblemCode(err) != "RESOURCE_NOT_FOUND" {
			return WorkspaceUpdate{}, err
		}
	}
	return WorkspaceUpdate{}, domain.Fail("RESOURCE_NOT_FOUND", "No saved update for this workspace.")
}

func updateHistoryFixture(t *testing.T, n int) (*Store, []string, []string) {
	t.Helper()
	s, _ := fixtureStore(t)
	dir := filepath.Join(s.Directory, updateDir)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	ws := make([]string, 10)
	for i := range ws {
		ws[i] = domain.ID("ws")
	}
	ids := make([]string, n)
	stamp := time.Now().Add(-time.Hour)
	for i := range ids {
		id := fmt.Sprintf("plan_00000000-0000-4000-8000-%012d", i)
		ids[i] = id
		j := updateJournal{Version: 1, Report: WorkspaceUpdate{ID: id, Workspace: ws[i%10], State: "complete", Catalog: "current", Projects: []UpdateRow{}, Operations: []string{}}}
		raw, err := domain.Encode(j)
		if err != nil {
			t.Fatal(err)
		}
		name := filepath.Join(dir, id+".json")
		if err = os.WriteFile(name, raw, 0600); err != nil {
			t.Fatal(err)
		}
		if err = os.Chtimes(name, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	return s, ws, ids
}
func TestLatestUpdateEvidence(t *testing.T) {
	s, ws, ids := updateHistoryFixture(t, 1000)
	ctx := t.Context()
	check := func(i int) {
		t.Helper()
		got, err := s.LatestWorkspaceUpdate(ctx, ws[i])
		want, e := s.referenceLatestUpdate(ctx, ws[i])
		if err != nil || e != nil || domain.Hash(got) != domain.Hash(want) {
			t.Fatalf("%d got %v %v, want %v %v", i, got.ID, err, want.ID, e)
		}
	}
	for i := range ws {
		check(i)
	}
	restarted, err := New(s.Directory, s.Validator)
	if err != nil {
		t.Fatal(err)
	}
	r, err := restarted.LatestWorkspaceUpdate(ctx, ws[0])
	if err != nil || r.ID != ids[990] {
		t.Fatal("cross-process hint lookup", r.ID, err)
	}
	indexFile := filepath.Join(s.Directory, updateIndexFile)
	if runtime.GOOS == "linux" || runtime.GOOS == "darwin" {
		if len(restarted.updates.hints) != 10 {
			t.Fatalf("expected ten persisted hints, got %d", len(restarted.updates.hints))
		}
	} else {
		// Without change evidence, every lookup must use the original journals.
		if len(restarted.updates.hints) != 0 {
			t.Fatal("cached unverified update hints")
		}
		if _, err := os.Stat(indexFile); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unexpected update index without change evidence: %v", err)
		}
	}
	if err = os.WriteFile(indexFile, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	restarted.updates.invalidate()
	r, err = restarted.LatestWorkspaceUpdate(ctx, ws[0])
	if err != nil || r.ID != ids[990] {
		t.Fatal("damaged disk index", r.ID, err)
	}
	if content, e := os.ReadFile(indexFile); e != nil || string(content) != "{" {
		t.Fatal("unreadable document overwritten")
	}
	if s.updates.hints != nil {
		s.updates.hints[ws[0]] = updateHint{ids[0], "damaged"}
	}
	check(0)
	name := filepath.Join(s.Directory, updateDir, ids[0]+".json")
	stamp := time.Now()
	if err := os.Chtimes(name, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	check(0)
	// Rewrite an unrelated candidate in place with the same modification time.
	raw, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(name, []byte(strings.Replace(string(raw), ws[0], ws[1], 1)), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Chtimes(name, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	check(1)
	check(0)
	if err = os.WriteFile(name, []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = s.LatestWorkspaceUpdate(ctx, ws[0])
	requireCode(t, err, "SCHEMA_INVALID")
	if err = os.Remove(name); err != nil {
		t.Fatal(err)
	}
	check(0)
	failures := make(chan error, 10)
	for i := range ws {
		go func() {
			j := updateJournal{Version: 1, Report: WorkspaceUpdate{ID: domain.ID("plan"), Workspace: ws[i], State: "complete"}}
			if e := s.saveUpdate(ctx, j); e != nil {
				failures <- e
				return
			}
			r, e := s.LatestWorkspaceUpdate(ctx, ws[i])
			if e == nil && r.ID != j.Report.ID {
				e = fmt.Errorf("stale workspace %d", i)
			}
			failures <- e
		}()
	}
	for range ws {
		if e := <-failures; e != nil {
			t.Fatal(e)
		}
	}
}

func TestUpdateFlowTenProjects(t *testing.T) {
	s, ws, _ := updateCheckouts(t, 10)
	ctx := WithUpdateRuntime(t.Context(), UpdateRuntime{Running: "1.38.0", Installed: "1.38.0", Process: "first"})
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	view, err := s.Load(ctx)
	must(err)
	_, local := view.Snapshot.Find(ws)
	dir := func(n int) string {
		if n == 0 {
			return filepath.Join(local.Root, "project")
		}
		return filepath.Join(local.Root, fmt.Sprintf("project-%02d", n))
	}
	remote := gitFixture(t, dir(0), "remote", "get-url", "origin")
	author := t.TempDir()
	gitFixture(t, local.Root, "clone", remote, author)
	gitFixture(t, author, "push", "origin", "HEAD:refs/heads/next")
	for _, n := range []int{4, 5, 8} {
		gitFixture(t, dir(n), "fetch", "origin")
		gitFixture(t, dir(n), "branch", "--set-upstream-to=origin/next")
	}
	commit := func(directory, msg string) {
		gitFixture(t, directory, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--allow-empty", "-m", msg)
	}
	commit(author, "advance")
	gitFixture(t, author, "push", "origin", "HEAD:refs/heads/next")
	must(os.WriteFile(filepath.Join(dir(6), "uncommitted"), []byte("keep"), 0600))
	commit(dir(7), "ahead")
	commit(dir(8), "diverged")
	s.Git = &gitclient.Client{Run: func(ctx context.Context, tool, cwd string, args ...string) ([]byte, error) {
		if filepath.Base(cwd) == "project-09" && slices.Contains(args, "fetch") {
			return nil, domain.Fail("GIT_FAILED", "secret fixture "+local.Root)
		}
		return gitclient.Execute(ctx, tool, cwd, args...)
	}}
	_, err = s.PrepareWorkspaceUpdate(ctx, ws, false)
	must(err)
	checked, err := s.UpdateFlow(ctx, ws, "")
	must(err)
	for _, row := range checked.Projects {
		if row.Remote != "unchecked" || row.RemoteAt != "" {
			t.Fatal("local status reported as verified")
		}
	}
	plan, err := s.PrepareWorkspaceUpdateWithConcurrency(ctx, ws, true, 2)
	must(err)
	summary, err := s.UpdateFlow(ctx, ws, plan.ID)
	must(err)
	expected := map[string]int{"current": 4, "ready": 2, "dirty": 1, "ahead": 1, "diverged": 1, "failed": 1}
	if domain.Hash(summary.Counts) != domain.Hash(expected) || len(summary.Projects) != 10 {
		t.Fatalf("unexpected totals %v %+v", summary.Counts, plan.Projects)
	}
	raw, err := domain.Encode(summary)
	must(err)
	if strings.Contains(string(raw), local.Root) || strings.Contains(string(raw), "secret fixture") {
		t.Fatal("local data leaked")
	}
	seen := map[string]bool{}
	failed := ""
	for _, item := range summary.Projects {
		if seen[item.ID] {
			t.Fatal("duplicate row")
		}
		seen[item.ID] = true
		if item.State == "failed" {
			failed = item.ID
			if item.Remote != "failed" {
				t.Fatal(item)
			}
		} else if item.Remote != "verified" || item.RemoteAt == "" {
			t.Fatal(item)
		}
	}
	restarted := WithUpdateRuntime(ctx, UpdateRuntime{Running: "1.38.0", Installed: "1.38.0", Process: "second"})
	page, err := s.WorkspaceUpdatePage(restarted, ws, UpdatePageQuery{ID: plan.ID, State: "ready", IncludeFlow: true})
	must(err)
	if page.Flow == nil || !page.Flow.RequiresReview || page.Flow.Review != "" || len(page.Flow.Projects) != 2 || page.Flow.Counts["current"] != 4 {
		t.Fatalf("invalid stale page evidence: %+v", page.Flow)
	}
	_, err = s.WorkspaceUpdateResult(restarted, ws, plan.ID, true)
	requireCode(t, err, "PLAN_STALE")
	_, err = s.WorkspaceUpdateResult(ctx, ws, plan.ID, true)
	must(err)
	done, err := s.UpdateFlow(ctx, ws, plan.ID)
	must(err)
	if done.Counts["updated"] != 2 || done.ID != summary.ID {
		t.Fatal(done.Counts)
	}
	for _, row := range done.Projects {
		if row.State == "updated" && (row.After == "" || row.Before == row.After) {
			t.Fatal(row)
		}
	}
	s.Git = nil
	retry, err := s.RetryFailedUpdate(ctx, ws, plan.ID)
	must(err)
	if retry.RetryOf != plan.ID || len(retry.Projects) != 1 || retry.Projects[0].ID != failed {
		t.Fatal(retry)
	}
}

func TestUpdateIntentCannotExpand(t *testing.T) {
	s, root, ws, repo := gitWorkspace(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	old := WithUpdateRuntime(t.Context(), UpdateRuntime{Running: "1.37.0", Installed: "1.38.0", Process: "before"})
	first, err := s.StartUpdate(old, ws, true, 2)
	must(err)
	if !first.Restart || first.StartedVersion != "1.37.0" {
		t.Fatal(first)
	}
	ctx := WithUpdateRuntime(t.Context(), UpdateRuntime{Running: "1.38.0", Installed: "1.38.0", Process: "after"})
	_, err = s.ResumeUpdate(ctx, ws, first.ID, first.Review)
	requireCode(t, err, "PLAN_STALE")
	second, err := s.UpdateFlow(ctx, ws, "")
	must(err)
	added := domain.ID("repo")
	must(s.locked(ctx, true, func(data *os.Root) error {
		v, err := s.loadBase(data, false)
		if err != nil {
			return err
		}
		snap := domain.Clone(v.Snapshot)
		w, _ := snap.Find(ws)
		w.Repositories = append(w.Repositories, domain.Repository{ID: added, DirectoryName: "new"})
		return s.commit(data, v, snap)
	}))
	_, err = s.ResumeUpdate(ctx, ws, first.ID, second.Review)
	requireCode(t, err, "PLAN_STALE")
	diff, err := s.UpdateFlow(ctx, ws, "")
	must(err)
	if !slices.Equal(diff.Added, []string{added}) || !slices.Equal(diff.Selected, []string{repo}) {
		t.Fatal(diff)
	}
	dir := filepath.Join(root, "project")
	before := gitFixture(t, dir, "rev-parse", "HEAD")
	tip := gitFixture(t, dir, "commit-tree", "HEAD^{tree}", "-p", before, "-m", "update")
	gitFixture(t, dir, "push", "origin", tip+":refs/heads/main")
	resumed, err := s.ResumeUpdate(ctx, ws, diff.ID, diff.Review)
	must(err)
	if resumed.Concurrency != 2 || resumed.ID != first.ID || len(resumed.Projects) != 1 || resumed.Projects[0].ID != repo {
		t.Fatal(resumed)
	}
	_, err = s.ResumeUpdate(ctx, ws, diff.ID, diff.Review)
	requireCode(t, err, "PLAN_STALE")
	if resumed.RequiresReview || resumed.State != "planned" || gitFixture(t, dir, "rev-parse", "HEAD") != before {
		t.Fatalf("reviewed additions must not block a fresh plan or trigger automatic apply: %+v", resumed)
	}
	page, err := s.WorkspaceUpdatePage(ctx, ws, UpdatePageQuery{ID: resumed.PlanID, IncludeFlow: true})
	must(err)
	if page.Flow == nil || page.Flow.RequiresReview || len(page.Projects) != 1 || page.Projects[0].ID != repo {
		t.Fatal(page)
	}
	_, err = s.WorkspaceUpdateResult(ctx, ws, resumed.PlanID, true)
	must(err)
	if gitFixture(t, dir, "rev-parse", "HEAD") != tip {
		t.Fatal("explicit apply did not advance the original target")
	}
	if _, err = os.Stat(filepath.Join(root, "new")); !os.IsNotExist(err) {
		t.Fatal("unexpected checkout")
	}
}
