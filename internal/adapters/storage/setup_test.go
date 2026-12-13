package storage

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"warigari/internal/domain"
)

func TestSetupReconnectAndResume(t *testing.T) {
	s, dir, ws, id, _ := handoffFixture(t)
	ctx := t.Context()
	tools := environmentFixtureTools()
	if err := setPinnedFixtureCatalog(t, s, ws, true); err != nil {
		t.Fatal(err)
	}
	r, err := s.PlanSetup(ctx, SetupInput{Workspace: ws, Mode: "reconnect"}, tools)
	if err != nil || r.Approval != "bind" {
		t.Fatalf("%+v %v", r, err)
	}
	store, err := New(s.Directory, s.Validator)
	if err != nil {
		t.Fatal(err)
	}
	store.Git = s.Git
	resumed, err := store.ContinueSetup(ctx, r.ID, "resume", "", tools)
	if err != nil || r.Review != resumed.Review {
		t.Fatalf("%+v %v", resumed, err)
	}
	job := context.WithValue(ctx, approvedJobContextKey{}, domain.ID("req"))
	result, err := store.ContinueSetup(job, r.ID, "apply", r.Review, tools)
	if err != nil || !result.Ready || len(result.Plans) != 1 || len(result.Jobs) != 1 {
		t.Fatalf("%+v %v", result, err)
	}
	_, err = s.ContinueSetup(job, r.ID, "apply", r.Review, tools)
	requireCode(t, err, "PLAN_STALE")
	check, err := s.PlanSetup(ctx, SetupInput{Workspace: ws, Mode: "selected", IDs: []string{id}, Names: []string{"MISSING_TOKEN"}}, tools)
	if err != nil || check.Ready || check.Stage != "credentials" {
		t.Fatalf("%+v %v", check, err)
	}
	cancelled, err := s.ContinueSetup(ctx, r.ID, "cancel", "", tools)
	if err != nil || !cancelled.Cancelled {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		t.Fatal(err)
	}
}
func TestSetupEmptyRoot(t *testing.T) {
	s, dir, ws, _, bare := handoffFixture(t)
	run := s.Git.Run
	s.Git.Run = func(ctx context.Context, tool, cwd string, args ...string) ([]byte, error) {
		if tool == "git" && (slices.Contains(args, "clone") || slices.Contains(args, "fetch")) {
			args = append([]string{"-c", "protocol.allow=never", "-c", "protocol.file.allow=always", "-c", fixtureRewrite(bare, "https://github.com/fixture/project.git")}, args...)
		}
		return run(ctx, tool, cwd, args...)
	}
	ctx := t.Context()
	tools := environmentFixtureTools()
	if err := setPinnedFixtureCatalog(t, s, ws, true); err != nil {
		t.Fatal(err)
	}
	r, err := s.PlanSetup(ctx, SetupInput{Workspace: ws, Mode: "reconnect"}, tools)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dir, filepath.Join(filepath.Dir(filepath.Dir(dir)), "saved-project")); err != nil {
		t.Fatal(err)
	}
	_, err = s.ContinueSetup(ctx, r.ID, "apply", r.Review, tools)
	requireCode(t, err, "PLAN_STALE")
	resumed, err := s.ContinueSetup(ctx, r.ID, "resume", "", tools)
	if err != nil || resumed.Review != "" || resumed.Stage != "checkout" {
		t.Fatalf("%+v %v", resumed, err)
	}
	all, err := s.PlanSetup(ctx, SetupInput{Workspace: ws, Mode: "all"}, tools)
	if err != nil || all.Approval != "clone" {
		t.Fatalf("%+v %v", all, err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("planning created a project")
	}

	job := context.WithValue(ctx, approvedJobContextKey{}, domain.ID("req"))
	result, err := s.ContinueSetup(job, all.ID, "apply", all.Review, tools)
	if err != nil || !result.Ready {
		t.Fatalf("%+v %v", result, err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "file")); err != nil || string(b) != "preserve" {
		t.Fatal("missing cloned contents", err)
	}
}
