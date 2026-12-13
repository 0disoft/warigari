package storage

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"warigari/internal/adapters/gitclient"
)

func TestWorkspaceHealthRecordedAndInspected(t *testing.T) {
	s, dir, ws, id, _ := handoffFixture(t)
	ctx := t.Context()
	tools := environmentFixtureTools()
	check := func(inspect bool, state, next string, names ...string) {
		t.Helper()
		report, err := s.WorkspaceHealthReport(ctx, ws, nil, names, inspect, tools)
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Validator.CheckTyped("workspace-health", report, nil); err != nil {
			t.Fatal(err)
		}
		if report.Total != 1 || report.Linked != 1 || report.Counts[state] != 1 || report.Projects[0].Next != next || report.Projects[0].ID != id || (report.CheckedAt != "") != inspect {
			t.Fatalf("expected %s/%s: %+v", state, next, report)
		}
	}
	git := s.Git
	s.Git = &gitclient.Client{Run: func(context.Context, string, string, ...string) ([]byte, error) {
		t.Fatal("metadata read launched Git")
		return nil, nil
	}}
	check(false, "unchecked", "verify")
	s.Git = git
	check(true, "ready", "open-project")
	check(true, "environment", "review-vault", "UNAVAILABLE_NAME")
	if err := os.WriteFile(filepath.Join(dir, ".node-version"), []byte("22.14.0"), 0600); err != nil {
		t.Fatal(err)
	}
	check(true, "environment", "install-runtime")
	if _, err := s.GitStatus(ctx, ws, []string{id}, false, false); err != nil {
		t.Fatal(err)
	}
	s.Git = &gitclient.Client{Run: func(context.Context, string, string, ...string) ([]byte, error) {
		t.Fatal("cached read launched Git")
		return nil, nil
	}}
	check(false, "review", "review-local-work")
	s.Git = git
	_, err := s.WorkspaceHealthReport(ctx, ws, []string{id, id}, nil, false, tools)
	requireCode(t, err, "INVALID_ARGUMENT")
}

func TestWorkspaceHealthRestoreAdvice(t *testing.T) {
	s, dir, ws, _, _ := handoffFixture(t)
	if err := setPinnedFixtureCatalog(t, s, ws, true); err != nil {
		t.Fatal(err)
	}
	check := func(want string) {
		t.Helper()
		report, err := s.WorkspaceHealthReport(t.Context(), ws, nil, nil, true, environmentFixtureTools())
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Validator.CheckTyped("workspace-health", report, nil); err != nil {
			t.Fatal(err)
		}
		if report.Linked != 0 || report.Counts["restore"] != 1 || report.Projects[0].Next != want {
			t.Fatalf("expected %s: %+v", want, report)
		}
	}
	check("review-existing-checkout")
	if err := os.Rename(dir, filepath.Join(filepath.Dir(filepath.Dir(dir)), "saved-project")); err != nil {
		t.Fatal(err)
	}
	check("clone")
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("inspection created a checkout")
	}
}
