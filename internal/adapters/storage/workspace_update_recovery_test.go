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
	syncatomic "sync/atomic"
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
			_, blocked := s.ReplanRemaining(ctx, ws, plan.ID)
			requireCode(t, blocked, "STATE_LOCKED")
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
	_, err = s.ReplanRemaining(ctx, ws, plan.ID)
	requireCode(t, err, "PLAN_BLOCKED")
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
	page, err := restarted.WorkspaceUpdatePage(ctx, ws[0], UpdatePageQuery{IncludeCoverage: true})
	if err != nil || page.ID != r.ID || page.Coverage == nil || !page.Coverage.Legacy {
		t.Fatal("page after restart with damaged index", page.ID, err)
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

func TestCompletedCoverage(t *testing.T) {
	s, _, ws := registeredFixture(t)
	ctx := t.Context()
	j := completedReport(t, ws, 17)
	obs := j.Intent.Observations
	obs[0].RemoteAt = "2026-11-20T12:01:00+02:00"
	obs[12].Remote = "failed"
	obs[13].Remote = "unchecked"
	obs[14].RemoteAt = "invalid"
	j.Intent.Observations = append(obs[:16], obs[15], UpdateObservation{ID: domain.ID("repo"), Remote: "failed"})
	if err := s.saveUpdate(ctx, j); err != nil {
		t.Fatal(err)
	}
	want := UpdateCoverage{Total: 17, Verified: 12, Failed: 1, Unchecked: 4, LatestVerifiedAt: "2026-11-20T10:01:00Z"}
	q := UpdatePageQuery{IncludeFlow: true, IncludeCoverage: true}
	first, err := s.WorkspaceUpdatePage(ctx, ws, q)
	if err != nil || first.Coverage == nil || *first.Coverage != want || len(first.Flow.Projects) != 12 {
		t.Fatal(err, first.Coverage)
	}
	first.Coverage.Total = 1
	first.Flow.Counts["updated"] = 0
	first.Flow.Projects[3].After = "corrupt"
	q.ID, q.Revision, q.State = j.Report.ID, first.Revision, "updated"
	filtered, err := s.WorkspaceUpdatePage(ctx, ws, q)
	if err != nil || *filtered.Coverage != want || filtered.Total != 4 || filtered.Flow.Counts["updated"] != 5 || len(filtered.Flow.Projects) != 5 || filtered.Flow.Projects[0].After != j.Report.Projects[3].Head {
		t.Fatal(err, filtered)
	}
	full, err := s.UpdateFlow(ctx, ws, q.ID)
	if err != nil {
		t.Fatal(err)
	}
	full.Compact([]string{obs[0].ID})
	if len(full.Projects) != 1 || *full.Coverage != want {
		t.Fatal(full)
	}
	path := filepath.Join(s.Directory, updateDir, q.ID+".json")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	obs[12].Remote = "verified"
	raw, err := domain.Encode(j)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(path, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.Chtimes(path, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	want.Verified++
	want.Failed--
	changed, err := s.WorkspaceUpdatePage(ctx, ws, q)
	if err != nil || changed.Revision == q.Revision || changed.Total != 17 || *changed.Coverage != want {
		t.Fatal(err, changed)
	}
	cancelled, stop := context.WithCancel(ctx)
	stop()
	if _, err = s.WorkspaceUpdatePage(cancelled, ws, q); err == nil {
		t.Fatal("cancelled read succeeded")
	}
	if err = os.WriteFile(path, append(raw, []byte("{}")...), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = s.WorkspaceUpdatePage(ctx, ws, q)
	requireCode(t, err, "SCHEMA_INVALID")
}

func TestCoverageEmptyAndLegacy(t *testing.T) {
	s, _, ws := registeredFixture(t)
	for _, legacy := range []bool{false, true} {
		j := completedReport(t, ws, 0)
		if legacy {
			j.Intent = nil
		}
		if err := s.saveUpdate(t.Context(), j); err != nil {
			t.Fatal(err)
		}
		page, err := s.WorkspaceUpdatePage(t.Context(), ws, UpdatePageQuery{ID: j.Report.ID, IncludeCoverage: true})
		if err != nil || page.Coverage == nil || *page.Coverage != (UpdateCoverage{Legacy: legacy}) {
			t.Fatal(err, page.Coverage)
		}
	}
}

func TestRemainingAfterFirst128(t *testing.T) {
	ctx := t.Context()
	s, root, ws, last := gitWorkspace(t)
	dir := filepath.Join(root, "project")
	head := gitFixture(t, dir, "rev-parse", "HEAD")
	publish := func(parent string) string {
		tip := gitFixture(t, dir, "commit-tree", "HEAD^{tree}", "-p", parent, "-m", "advance")
		gitFixture(t, dir, "push", "origin", tip+":refs/heads/main")
		return tip
	}
	first := publish(head)
	plan, err := s.PrepareWorkspaceUpdate(ctx, ws, true)
	if err != nil || plan.State != "planned" {
		t.Fatal(plan, err)
	}
	j, err := s.loadUpdate(ctx, ws, plan.ID)
	if err != nil {
		t.Fatal(err)
	}
	// Keep the final real checkout and model the durable checkpoint immediately
	// after a full group. All completed IDs remain registered on this device.
	done := make([]UpdateRow, 128)
	for k := range done {
		id := domain.ID("repo")
		done[k] = UpdateRow{ID: id, Path: fmt.Sprintf("done-%03d", k), State: "updated", Target: first, Head: first}
		j.Intent.Targets[id] = domain.Hash(id)
		j.Intent.Observations = append(j.Intent.Observations, UpdateObservation{ID: id, State: "ready", Remote: "verified", RemoteAt: "2026-11-20T10:00:00Z"})
	}
	j.Report.Projects = append(done, j.Report.Projects...)
	j.Report.Operations = append(j.Report.Operations, domain.ID("op"))
	if err = s.saveUpdate(ctx, j); err != nil {
		t.Fatal(err)
	}
	next := publish(first)
	// Force a local tracking-tip change even when push did not update it.
	gitFixture(t, dir, "fetch", "origin")
	f, err := s.ReviewUpdate(ctx, ws, plan.ID)
	if err != nil || !f.RequiresReview || !slices.Equal(f.Details.Remaining, []string{last}) {
		t.Fatal(err, f.RequiresReview)
	}
	if err = s.locked(ctx, true, func(data *os.Root) error {
		v, e := s.loadBase(data, false)
		if e != nil {
			return e
		}
		snap := domain.Clone(v.Snapshot)
		w, _ := snap.Find(ws)
		for _, row := range done {
			w.Repositories = append(w.Repositories, domain.Repository{ID: row.ID, DirectoryName: row.Path})
		}
		w.Repositories = append(w.Repositories, domain.Repository{ID: domain.ID("repo"), DirectoryName: "new"})
		return s.commit(data, v, snap)
	}); err != nil {
		t.Fatal(err)
	}
	var pulls syncatomic.Int32
	s.Git = &gitclient.Client{Run: func(ctx context.Context, tool, cwd string, args ...string) ([]byte, error) {
		if slices.Contains(args, "pull") {
			pulls.Add(1)
		}
		if strings.Contains(cwd, "done-") || filepath.Base(cwd) == "new" {
			t.Errorf("replayed %s", cwd)
		}
		return gitclient.Execute(ctx, tool, cwd, args...)
	}}
	fresh, err := s.ReplanRemaining(ctx, ws, plan.ID)
	if err != nil || fresh.RetryOf != plan.ID || fresh.ID == plan.ID || len(fresh.Projects) != 1 || fresh.Projects[0].ID != last || fresh.Projects[0].Target != next || pulls.Load() != 0 || gitFixture(t, dir, "rev-parse", "HEAD") != head {
		t.Fatal(fresh, err, pulls.Load())
	}
	retired, err := s.loadUpdate(ctx, ws, plan.ID)
	if err != nil || retired.Version != 2 || !retired.Retired {
		t.Fatal("retirement must reject older readers", err)
	}
	_, err = s.WorkspaceUpdateResult(ctx, ws, plan.ID, true)
	requireCode(t, err, "PLAN_STALE")
	_, err = s.ReplanRemaining(ctx, ws, plan.ID)
	requireCode(t, err, "PLAN_STALE")
	if pulls.Load() != 0 {
		t.Fatal("pull before approval")
	}
	result, err := s.WorkspaceUpdateResult(ctx, ws, fresh.ID, true)
	if err != nil || pulls.Load() != 1 || result.Projects[0].State != "updated" || gitFixture(t, dir, "rev-parse", "HEAD") != next {
		t.Fatal(result, err, pulls.Load())
	}
}

func TestReviewCheckoutChanges(t *testing.T) {
	ctx := t.Context()
	s, root, ws, id := gitWorkspace(t)
	dir := filepath.Join(root, "project")
	head := gitFixture(t, dir, "rev-parse", "HEAD")
	tip := gitFixture(t, dir, "commit-tree", "HEAD^{tree}", "-p", head, "-m", "next")
	gitFixture(t, dir, "push", "origin", tip+":refs/heads/main")
	r, err := s.PrepareWorkspaceUpdate(ctx, ws, true)
	if err != nil {
		t.Fatal(err)
	}
	check := func(ctx context.Context, want string) {
		t.Helper()
		f, err := s.ReviewUpdate(ctx, ws, r.ID)
		if err != nil || f.Details == nil || f.Details.CheckedAt == "" || len(f.Details.Reasons) != 1 || f.Details.Reasons[0].Code != want || !slices.Equal(f.Details.Reasons[0].IDs, []string{id}) {
			t.Fatal(err, f.Details)
		}
		_, err = s.WorkspaceUpdateResult(ctx, ws, r.ID, true)
		requireCode(t, err, "PLAN_STALE")
		if !strings.Contains(err.Error(), want) {
			t.Fatal(err)
		}
	}
	gitFixture(t, dir, "update-ref", "refs/remotes/origin/main", head)
	check(ctx, "upstream")
	gitFixture(t, dir, "update-ref", "refs/remotes/origin/main", tip)
	if err = os.WriteFile(filepath.Join(dir, "dirty"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	check(ctx, "dirty")
	if err = os.Remove(filepath.Join(dir, "dirty")); err != nil {
		t.Fatal(err)
	}
	gitFixture(t, dir, "commit", "--allow-empty", "-m", "local")
	check(ctx, "diverged")
}

func TestReviewSelectionReasons(t *testing.T) {
	s, _, ws, id := gitWorkspace(t)
	v, err := s.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	w, l := v.Snapshot.Find(ws)
	l.Bindings = nil
	p := placementPolicy{}
	targets, _ := updateTargets(w, l, p)
	i := updateIntent{ID: domain.ID("plan"), Workspace: ws, State: "planned", Targets: targets, CatalogRevision: v.Snapshot.CatalogRevision(), Process: "old"}
	extra := domain.ID("repo")
	for _, code := range []string{"added", "placement", "excluded", "policy", "restart"} {
		t.Run(code, func(t *testing.T) {
			view := v
			view.Snapshot = domain.Clone(v.Snapshot)
			w, l := view.Snapshot.Find(ws)
			policy := p
			rt := UpdateRuntime{Process: "old"}
			affected := id
			switch code {
			case "added":
				w.Repositories = append(w.Repositories, domain.Repository{ID: extra, DirectoryName: "addition"})
				affected = extra
			case "placement":
				l.Root = filepath.Join(l.Root, "moved")
			case "excluded":
				policy.Excluded = []exclusion{{Workspace: ws, Repository: id}}
			case "policy":
				policy.Revision = domain.Hash("excluded then restored")
			case "restart":
				rt.Process = "next"
			}
			f, e := flowReview(WithUpdateRuntime(t.Context(), rt), i, view, policy, nil, nil)
			if e != nil || !f.RequiresReview || !slices.ContainsFunc(f.Details.Reasons, func(r ReviewReason) bool { return r.Code == code && slices.Equal(r.IDs, []string{affected}) }) {
				t.Fatal(e, f.Details)
			}
		})
	}
}

func TestResumeAfterFinalizedGroupBeforeCheckpoint(t *testing.T) {
	s, ws, ids := updateCheckouts(t, 2)
	ctx := t.Context()
	view, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, local := view.Snapshot.Find(ws)
	dir := filepath.Join(local.Root, "project")
	head := gitFixture(t, dir, "rev-parse", "HEAD")
	tip := gitFixture(t, dir, "commit-tree", "HEAD^{tree}", "-p", head, "-m", "next")
	gitFixture(t, dir, "push", "origin", tip+":refs/heads/main")
	r, err := s.PrepareWorkspaceUpdate(ctx, ws, true)
	if err != nil {
		t.Fatal(err)
	}
	j, err := s.loadUpdate(ctx, ws, r.ID)
	if err != nil {
		t.Fatal(err)
	}
	// Reduce the group size to one to exercise both checkpoints with real Git.
	j.Groups = nil
	var first GitPlan
	for k, id := range ids {
		p, e := s.updatePlan(ctx, ws, "repo.pull", []string{id}, domain.ID("plan"), r.Concurrency)
		if e != nil {
			t.Fatal(e)
		}
		j.Groups = append(j.Groups, updateGroup{[]string{id}, p.Plan.ID, gitFingerprint(p)})
		if k == 0 {
			first = p
		}
	}
	if err = s.saveUpdate(ctx, j); err != nil {
		t.Fatal(err)
	}
	if err = s.runUpdateGroup(gitclient.WithReviewedTips(ctx, map[string]string{ids[0]: tip}), first, r.indexRows(), &r, nil); err != nil {
		t.Fatal(err)
	}
	// No saveUpdate here. The Git journal is the only evidence of completion.
	restarted, err := New(s.Directory, s.Validator)
	if err != nil {
		t.Fatal(err)
	}
	current, err := restarted.ReviewUpdate(ctx, ws, "")
	if err != nil || current.Details == nil || !slices.Equal(current.Details.Remaining, ids[1:]) || current.Counts["updated"] != 1 {
		t.Fatal(err, current.Details, current.Counts)
	}
	lock := s.batchLock(r.ID)
	ok, err := lock.TryLock()
	if err != nil || !ok {
		t.Fatal(err)
	}
	_, err = restarted.ReplanRemaining(ctx, ws, r.ID)
	lock.Close()
	requireCode(t, err, "STATE_LOCKED")
	fresh, err := restarted.ResumeUpdate(ctx, ws, current.ID, current.Review)
	if err != nil || fresh.RetryOf != r.ID || len(fresh.Projects) != 1 || fresh.Projects[0].ID != ids[1] || fresh.Counts["ready"] != 1 {
		t.Fatal(err, fresh)
	}
	paths := r.indexRows()
	if gitFixture(t, filepath.Join(local.Root, paths[ids[0]].Path), "rev-parse", "HEAD") != tip || gitFixture(t, filepath.Join(local.Root, paths[ids[1]].Path), "rev-parse", "HEAD") != head {
		t.Fatal("resume advanced the remaining checkout")
	}
	old, err := restarted.ReviewUpdate(ctx, ws, r.ID)
	if err != nil || len(old.Details.Remaining) > 0 || old.Details.Reasons[0].Code != "retired" {
		t.Fatal(err, old.Details)
	}
}
