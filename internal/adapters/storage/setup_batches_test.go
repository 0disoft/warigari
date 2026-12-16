package storage

import (
	"context"
	"fmt"
	"os"
	"slices"
	"testing"
	"warigari/internal/domain"
)

func setupFixtureProjects(t *testing.T, n int, onlyEnds bool) (*Store, string, []string, string) {
	t.Helper()
	s, _, ws, _, bare := handoffFixture(t)
	ids := make([]string, n)
	err := s.locked(t.Context(), true, func(root *os.Root) error {
		v, err := s.loadBase(root, false)
		if err != nil {
			return err
		}
		snapshot := domain.Clone(v.Snapshot)
		w, local := snapshot.Find(ws)
		local.Bindings = []domain.Binding{}
		w.Repositories = nil
		for i := range ids {
			name := fmt.Sprintf("fixture-%04d", i)
			ids[i] = domain.ID("repo")
			repo := domain.Repository{ID: ids[i], DirectoryName: name}
			if !onlyEnds || i == 0 || i == n-1 {
				repo.GitHub = &domain.GitHub{Host: "github.com", Owner: "fixture", Name: name}
			}
			w.Repositories = append(w.Repositories, repo)
		}
		return s.commit(root, v, snapshot)
	})
	if err != nil {
		t.Fatal(err)
	}
	return s, ws, ids, bare
}
func TestSetupBatchSelection(t *testing.T) {
	s, ws, ids, _ := setupFixtureProjects(t, 513, false)
	slices.Reverse(ids)
	report, err := s.CheckHandoff(t.Context(), ws, ids[:500], "https")
	if err != nil || len(report.Projects) != 500 {
		t.Fatalf("handoff: %v", err)
	}
	for i, row := range report.Projects {
		if row.RepositoryID != ids[i] {
			t.Fatalf("handoff order at %d", i)
		}
	}
	if err := s.Validator.CheckTyped("handoff", report, nil); err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{500, 513} {
		report, err := s.PlanSetup(t.Context(), SetupInput{Workspace: ws, Mode: "selected", IDs: ids[:n]}, environmentFixtureTools())
		if err != nil {
			t.Fatal(err)
		}
		if len(report.Batches) != (n+127)/128 || len(report.clones) != len(report.Batches) {
			t.Fatalf("unexpected batch count: %d / %d", len(report.Batches), len(report.clones))
		}
		if err := s.Validator.CheckTyped("setup", report, nil); err != nil {
			t.Fatal(err)
		}
		for i, b := range report.Batches {
			if b.Waiting != min(128, n-i*128) || !slices.Equal(b.IDs, ids[i*128:i*128+b.Waiting]) {
				t.Fatal("unexpected selection order")
			}
		}
	}
}
func TestSetupBatchPartialResume(t *testing.T) {
	s, ws, ids, bare := setupFixtureProjects(t, 129, true)
	run := s.Git.Run
	fail := true
	s.Git.Run = func(ctx context.Context, tool, cwd string, args ...string) ([]byte, error) {
		if tool == "git" && slices.Contains(args, "clone") {
			rewrite := []string{"-c", "protocol.allow=never", "-c", "protocol.file.allow=always", "-c", fixtureRewrite(bare, "https://github.com/fixture/fixture-0000.git")}
			if !fail {
				rewrite = append(rewrite, "-c", fixtureRewrite(bare, "https://github.com/fixture/fixture-0128.git"))
			}
			args = append(rewrite, args...)
		}
		return run(ctx, tool, cwd, args...)
	}
	tools := environmentFixtureTools()
	ctx := t.Context()
	review, err := s.PlanSetup(ctx, SetupInput{Workspace: ws, Mode: "selected", IDs: ids}, tools)
	if err != nil || len(review.clones) != 2 {
		t.Fatalf("review %d %v", len(review.clones), err)
	}
	apply := func(token string) (SetupReport, error) {
		return s.ContinueSetup(context.WithValue(ctx, approvedJobContextKey{}, domain.ID("req")), review.ID, "apply", token, tools)
	}
	partial, err := apply(review.Review)
	if err == nil || partial.Batches[0].Done != 1 || partial.Batches[1].Failed != 1 {
		t.Fatalf("partial: %v %d %d", err, partial.Batches[0].Done, partial.Batches[1].Failed)
	}
	fail = false
	resume, err := s.ContinueSetup(ctx, review.ID, "resume", "", tools)
	if err != nil || len(resume.clones) != 1 || resume.clones[0].index != 1 {
		t.Fatalf("resume: %v %d", err, len(resume.clones))
	}
	result, err := apply(resume.Review)
	if err != nil || result.Batches[1].Done != 1 || result.Batches[0].Plan != partial.Batches[0].Plan {
		t.Fatalf("retry: %v", err)
	}
}

func TestIndependentCloneGroups(t *testing.T) {
	s, ws, ids, bare := setupFixtureProjects(t, 129, true)
	run := s.Git.Run
	s.Git.Run = func(ctx context.Context, tool, cwd string, args ...string) ([]byte, error) {
		if slices.Contains(args, "clone") {
			if slices.Contains(args, "https://github.com/fixture/fixture-0000.git") {
				return nil, domain.Fail("GIT_FAILED", "test failure")
			}
			args = append([]string{"-c", "protocol.allow=never", "-c", "protocol.file.allow=always", "-c", fixtureRewrite(bare, "https://github.com/fixture/fixture-0128.git")}, args...)
		}
		return run(ctx, tool, cwd, args...)
	}
	ctx := t.Context()
	tools := environmentFixtureTools()
	r, err := s.PlanSetup(ctx, SetupInput{Workspace: ws, Mode: "selected", IDs: ids, ContinueIndependent: true}, tools)
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.ContinueSetup(context.WithValue(ctx, approvedJobContextKey{}, domain.ID("req")), r.ID, "apply", r.Review, tools)
	requireCode(t, err, "PARTIAL_FAILURE")
	if len(result.Batches) != 2 || result.Batches[0].Failed != 1 || result.Batches[0].Operation == "" || result.Batches[1].Done != 1 {
		t.Fatal(result.Batches)
	}
}
