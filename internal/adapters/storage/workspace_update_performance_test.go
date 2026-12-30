package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"sync"
	syncatomic "sync/atomic"
	"testing"
	"time"
	"warigari/internal/adapters/gitclient"
	"warigari/internal/domain"
)

func updateCheckouts(t *testing.T, n int) (*Store, string, []string) {
	t.Helper()
	s, root, ws, id := gitWorkspace(t)
	remote := gitFixture(t, filepath.Join(root, "project"), "remote", "get-url", "origin")
	for i := 1; i < n; i++ {
		name := fmt.Sprintf("project-%02d", i)
		gitFixture(t, root, "clone", remote, name)
		if _, err := s.Execute(t.Context(), change("repo.add", ws, map[string]any{"relativePath": name, "categoryId": nil})); err != nil {
			t.Fatal(err)
		}
	}
	view, err := s.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	w, _ := view.Snapshot.Find(ws)
	ids := []string{}
	for _, r := range w.Repositories {
		ids = append(ids, r.ID)
	}
	if len(ids) != n || !slices.Contains(ids, id) {
		t.Fatal(ids)
	}
	return s, ws, ids
}

func TestWorkspaceUpdateInspectionCost(t *testing.T) {
	const n = 6
	s, ws, ids := updateCheckouts(t, n)
	v, err := s.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	_, local := v.Snapshot.Find(ws)
	if err = os.Rename(filepath.Join(local.Root, "project-02"), filepath.Join(local.Root, "moved")); err != nil {
		t.Fatal(err)
	}
	var probes, calls syncatomic.Int32
	s.Git = &gitclient.Client{Run: func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
		calls.Add(1)
		if slices.Contains(args, "status") {
			probes.Add(1)
		}
		return gitclient.Execute(ctx, tool, dir, args...)
	}}
	for _, fetch := range []bool{false, true} {
		probes.Store(0)
		calls.Store(0)
		start := time.Now()
		r, err := s.PrepareWorkspaceUpdate(t.Context(), ws, fetch)
		t.Logf("fetch=%v total=%d status=%d elapsed=%v", fetch, calls.Load(), probes.Load(), time.Since(start))
		if err != nil || len(r.Projects) != n {
			t.Fatalf("%+v %v", r, err)
		}
		// Check inspects once. Fetch also revalidates before admission and
		// reads status immediately before and after each remote operation.
		perRepository := 1
		if fetch {
			perRepository = 4
		}
		if probes.Load() != int32((n-1)*perRepository) {
			t.Fatalf("unexpected status calls: %d", probes.Load())
		}
		for i, row := range r.Projects {
			want := "current"
			if row.Path == "project-02" {
				want = "held"
			}
			if row.ID != ids[i] || row.State != want {
				t.Fatalf("row %d: %+v", i, row)
			}
		}
	}
}

func TestGitPlanParallelLimitAndOrder(t *testing.T) {
	s, ws, ids := updateCheckouts(t, 4)
	slices.Reverse(ids)
	var active, peak syncatomic.Int32
	joined := make(chan struct{})
	var once sync.Once
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	s.Git = &gitclient.Client{Run: func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
		if slices.Contains(args, "status") {
			n := active.Add(1)
			defer active.Add(-1)
			for old := peak.Load(); n > old; old = peak.Load() {
				if peak.CompareAndSwap(old, n) {
					break
				}
			}
			if n == 2 {
				once.Do(func() { close(joined) })
			}
			select {
			case <-joined:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return gitclient.Execute(ctx, tool, dir, args...)
	}}
	for _, limit := range []int{2, 1} {
		peak.Store(0)
		p, err := s.GitPrepare(ctx, change("repo.pull", ws, map[string]any{"repositoryIds": ids, "concurrency": limit}), false)
		if err != nil {
			t.Fatal(err)
		}
		if peak.Load() != int32(limit) || active.Load() != 0 {
			t.Fatalf("limit=%d peak=%d active=%d", limit, peak.Load(), active.Load())
		}
		for i, id := range ids {
			if p.Targets[i].Repository.ID != id || p.Targets[i].Error != nil || p.Plan.Actions[i]["entityId"] != id || p.Plan.Preconditions[i].(map[string]any)["actionId"] != p.Plan.Actions[i]["id"] {
				t.Fatalf("incorrect action for %s", id)
			}
		}
	}
}

func TestGitPlanCancellationStopsWorkers(t *testing.T) {
	s, ws, ids := updateCheckouts(t, 3)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	var calls syncatomic.Int32
	s.Git = &gitclient.Client{Run: func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
		calls.Add(1)
		cancel()
		return nil, ctx.Err()
	}}
	_, err := s.GitPrepare(ctx, change("repo.fetch", ws, map[string]any{"repositoryIds": ids, "concurrency": 1}), true)
	if err == nil || calls.Load() != 1 {
		t.Fatalf("cancelled plan: %d calls, %v", calls.Load(), err)
	}
	plans, err := s.GitPlans(t.Context())
	if err != nil || len(plans) != 0 {
		t.Fatalf("published cancelled plan: %v %v", plans, err)
	}
}

func TestWorkspaceUpdateLegacyFingerprint(t *testing.T) {
	s, root, ws, id := gitWorkspace(t)
	ctx := t.Context()
	dir := filepath.Join(root, "project")
	remote := gitFixture(t, dir, "remote", "get-url", "origin")
	author := t.TempDir()
	gitFixture(t, root, "clone", remote, author)
	gitFixture(t, author, "-c", "user.name=Fixture", "-c", "user.email=a@example.invalid", "commit", "--allow-empty", "-m", "next")
	gitFixture(t, author, "push", "origin", "main")
	r, err := s.PrepareWorkspaceUpdate(ctx, ws, true)
	if err != nil || len(r.Projects) != 1 || r.Projects[0].State != "ready" {
		t.Fatalf("fetch: %+v %v", r, err)
	}
	r.Concurrency = 0
	tip := gitFixture(t, dir, "rev-parse", "@{upstream}")
	// Reproduce the arguments and request digest recorded by v1.29 and v1.30.
	planID := domain.ID("plan")
	args := map[string]any{"repositoryIds": []string{id}}
	p, err := s.GitPrepare(ctx, Change{Command: "repo.pull", WorkspaceID: ws, Arguments: args, RequestID: domain.StableID("req", planID), RequestDigest: domain.Hash(args)}, false)
	if err != nil {
		t.Fatal(err)
	}
	p.Plan.ID = planID
	j := updateJournal{Version: 1, Report: r, Groups: []updateGroup{{IDs: []string{id}, PlanID: planID, Fingerprint: gitFingerprint(p)}}}
	if err = s.saveUpdate(ctx, j); err != nil {
		t.Fatal(err)
	}
	result, err := s.WorkspaceUpdateResult(ctx, ws, r.ID, true)
	if err != nil || result.State != "complete" || result.Projects[0].State != "updated" || gitFixture(t, dir, "rev-parse", "HEAD") != tip {
		t.Fatalf("legacy review: %+v %v", result, err)
	}
}

// Five warmups and 30 interleaved observations per path. Timing is reported,
// not asserted on shared CI hosts.
func measureUpdateReads(t *testing.T, legacy, current func()) {
	t.Helper()
	samples := [2][]time.Duration{}
	for i := range 35 {
		for k := range 2 {
			index := (i + k) % 2
			start := time.Now()
			if index == 0 {
				legacy()
			} else {
				current()
			}
			if i >= 5 {
				samples[index] = append(samples[index], time.Since(start))
			}
		}
	}
	for _, s := range samples {
		slices.Sort(s)
	}
	a, b := samples[0][28], samples[1][28]
	t.Logf("p95 full=%v optimized=%v reduction=%.2f%%", a, b, 100*(1-float64(b)/float64(a)))
}
func TestUpdateReadMeasurements(t *testing.T) {
	if os.Getenv("WARIGARI_MEASURE_UPDATES") != "1" {
		t.Skip("opt in to local I/O timing")
	}
	for _, size := range []int{1000, 10000} {
		t.Run(fmt.Sprintf("latest-%d", size), func(t *testing.T) {
			s, ws, _ := updateHistoryFixture(t, size)
			run := func(f func(context.Context, string) (WorkspaceUpdate, error)) func() {
				return func() {
					r, e := f(t.Context(), ws[0])
					if e != nil || r.Workspace != ws[0] {
						t.Fatal(r.ID, e)
					}
				}
			}
			measureUpdateReads(t, run(s.referenceLatestUpdate), run(s.LatestWorkspaceUpdate))
		})
	}
}

func TestSavedReportPages(t *testing.T) {
	for _, size := range []int{100, 500, 2000} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			s, _ := fixtureStore(t)
			ctx := t.Context()
			ws, id := domain.ID("ws"), domain.ID("plan")
			var calls syncatomic.Int32
			s.Git = &gitclient.Client{Run: func(context.Context, string, string, ...string) ([]byte, error) {
				calls.Add(1)
				return nil, fmt.Errorf("unexpected Git read")
			}}
			states := []string{"current", "updated", "dirty", "held", "ahead", "behind", "diverged", "failed", "ready"}
			rows := map[string][]UpdateRow{}
			r := WorkspaceUpdate{ID: id, Workspace: ws, Catalog: "current", State: "planned", Operations: []string{}, Projects: []UpdateRow{}}
			for i := range size {
				state := states[i%len(states)]
				row := UpdateRow{ID: domain.ID("repo"), Path: fmt.Sprintf("development/project-%d", i), State: state, Head: fmt.Sprintf("%040x", i)}
				if state == "ready" {
					row.Target = fmt.Sprintf("%040x", i+1)
				}
				rows[state] = append(rows[state], row)
				r.Projects = append(r.Projects, row)
			}
			if err := s.saveUpdate(ctx, updateJournal{Version: 1, Report: r}); err != nil {
				t.Fatal(err)
			}
			original, err := s.WorkspaceUpdateResult(ctx, ws, id, false)
			if err != nil {
				t.Fatal(err)
			}
			rows[""] = original.Projects
			page := func(q UpdatePageQuery) UpdatePage {
				t.Helper()
				p, e := s.WorkspaceUpdatePage(ctx, ws, q)
				if e != nil {
					t.Fatal(e)
				}
				return p
			}
			first := page(UpdatePageQuery{})
			for state, want := range rows {
				var got []UpdateRow
				for n := 1; ; n++ {
					p := page(UpdatePageQuery{ID: id, Page: n, State: state, Revision: first.Revision})
					if p.Total != len(want) || p.Page != n || len(p.Projects) > updatePageSize || p.Counts["ready"] != len(rows["ready"]) {
						t.Fatalf("bad counts or page: %s %d", state, n)
					}
					got = append(got, p.Projects...)
					if p.PageCount == n {
						break
					}
				}
				if !reflect.DeepEqual(got, want) {
					t.Fatalf("order or targets changed: %s", state)
				}
			}
			full, _ := json.Marshal(original)
			part, _ := json.Marshal(first)
			if size >= 500 && len(part)*10 > len(full)*4 {
				t.Fatal("page too large")
			}
			t.Logf("projects=%d bytes=%d/%d Git calls=%d", size, len(full), len(part), calls.Load())
			if os.Getenv("WARIGARI_MEASURE_UPDATES") == "1" {
				for _, paged := range []bool{false, true} {
					var start, end runtime.MemStats
					for i := range 35 {
						if i == 5 {
							runtime.ReadMemStats(&start)
						}
						if paged {
							_, err = json.Marshal(page(UpdatePageQuery{ID: id}))
						} else {
							loaded, e := s.WorkspaceUpdateResult(ctx, ws, id, false)
							if e != nil {
								t.Fatal(e)
							}
							_, err = json.Marshal(loaded)
						}
						if err != nil {
							t.Fatal(err)
						}
					}
					runtime.ReadMemStats(&end)
					t.Logf("paged=%t mean allocated bytes/read+encode=%d", paged, (end.TotalAlloc-start.TotalAlloc)/30)
				}
			}
			if calls.Load() != 0 {
				t.Fatal("reading a report started Git")
			}
			r.Projects[0].State = "failed"
			if err := s.saveUpdate(ctx, updateJournal{Version: 1, Report: r}); err != nil {
				t.Fatal(err)
			}
			changed := page(UpdatePageQuery{ID: id, Page: 2, State: "ready", Revision: first.Revision})
			if changed.Revision == first.Revision || changed.Page != 1 || changed.Total != size || changed.Projects[0].State != "failed" {
				t.Fatal("stale page")
			}
			_, err = s.WorkspaceUpdatePage(ctx, domain.ID("ws"), UpdatePageQuery{ID: id})
			requireCode(t, err, "RESOURCE_NOT_FOUND")
		})
	}
}

func completedReport(t *testing.T, ws string, n int) updateJournal {
	t.Helper()
	id := domain.ID("plan")
	i := &updateIntent{Version: 1, ID: domain.ID("plan"), Workspace: ws, PlanID: id, State: "complete", Targets: map[string]string{}, Fetch: true}
	r := WorkspaceUpdate{ID: id, Workspace: ws, State: "complete", Catalog: "current", Operations: []string{}, Projects: []UpdateRow{}}
	for k := range n {
		key := domain.ID("repo")
		i.Targets[key] = domain.Hash(key)
		state := "current"
		if k%4 == 3 {
			state = "updated"
		}
		r.Projects = append(r.Projects, UpdateRow{ID: key, State: state, Path: fmt.Sprintf("development/project-%d", k), Head: fmt.Sprintf("%040x", k+1)})
		i.Observations = append(i.Observations, UpdateObservation{ID: key, State: "current", Remote: "verified", RemoteAt: "2026-11-20T10:00:00Z"})
	}
	return updateJournal{Version: 1, Intent: i, Report: r}
}

func TestCompletedPageMeasurements(t *testing.T) {
	if os.Getenv("WARIGARI_MEASURE_UPDATES") != "1" {
		t.Skip("opt in to local I/O timing")
	}
	for _, n := range []int{100, 500, 2000} {
		s, _, ws := registeredFixture(t)
		s.Git = &gitclient.Client{Run: func(context.Context, string, string, ...string) ([]byte, error) {
			t.Fatal("unexpected Git read")
			return nil, nil
		}}
		j := completedReport(t, ws, n)
		if err := s.saveUpdate(t.Context(), j); err != nil {
			t.Fatal(err)
		}
		for k := range 999 {
			id := domain.ID("plan")
			data, err := json.Marshal(updateJournal{Version: 1, Report: WorkspaceUpdate{ID: id, Workspace: ws, State: "complete"}})
			if err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(s.Directory, updateDir, id+".json")
			if err = os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			stamp := time.Unix(int64(k+1000000000), 0)
			if err = os.Chtimes(path, stamp, stamp); err != nil {
				t.Fatal(err)
			}
		}
		for run := range 35 {
			s.updates.invalidate()
			if err := os.Remove(filepath.Join(s.Directory, updateIndexFile)); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			q := UpdatePageQuery{IncludeFlow: true, IncludeCoverage: true}
			for step := range 3 {
				var a, b runtime.MemStats
				runtime.ReadMemStats(&a)
				start := time.Now()
				page, err := s.WorkspaceUpdatePage(t.Context(), ws, q)
				elapsed := time.Since(start)
				runtime.ReadMemStats(&b)
				if err != nil || page.ID != j.Report.ID || len(page.Projects) != 12 || page.Flow == nil || len(page.Flow.Projects) != 12 {
					t.Fatal(page.ID, err)
				}
				if run >= 5 {
					t.Logf("sample %d %t %d %d", n, step == 0, elapsed.Microseconds(), b.TotalAlloc-a.TotalAlloc)
				}
				q.ID, q.Revision, q.State = page.ID, page.Revision, []string{"updated", "current", ""}[step]
			}
		}
	}
}
