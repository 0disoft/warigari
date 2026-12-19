package storage

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"warigari/internal/domain"
)

func TestWorkspaceLocations(t *testing.T) {
	s, dir, ws, id, bare := handoffFixture(t)
	ctx := t.Context()
	root := filepath.Dir(dir)
	other := filepath.Join(root, "other")
	gitFixture(t, root, "clone", bare, "other")
	gitFixture(t, other, "remote", "set-url", "origin", "https://github.com/fixture/project.git")
	gitFixture(t, other, "-c", "user.name=Fixture", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-m", "local change")
	if err := os.WriteFile(filepath.Join(other, "draft"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	gitFixture(t, other, "worktree", "add", "-b", "companion", filepath.Join(root, "linked"))
	inspect := func() *LocationReport {
		t.Helper()
		report, err := s.WorkspaceLocations(ctx, ws, []string{id})
		if err != nil {
			t.Fatal(err)
		}
		if err := s.Validator.CheckTyped("workspace-health", report, nil); err != nil {
			t.Fatal(err)
		}
		if report.Locations == nil || len(report.Locations.Projects) != 1 {
			t.Fatalf("missing report: %+v", report)
		}
		return report.Locations
	}
	result := inspect()
	row := result.Projects[0]
	if row.State != "verified" || !slices.Equal(row.Paths, []string{"other", "project"}) || len(row.Reconnect) != 0 {
		t.Fatalf("unexpected copies: %+v", row)
	}
	if len(result.Linked) != 1 || result.Linked[0].Main != "other" || result.Linked[0].Branch != "companion" || result.Linked[0].Head != result.Checkouts["other"].Head {
		t.Fatalf("worktree: %+v", result.Linked)
	}
	item := result.Checkouts["other"]
	if item.Dirty == nil || !*item.Dirty || item.Outgoing == nil || *item.Outgoing != 1 || item.Head == result.Checkouts["project"].Head {
		t.Fatalf("local work: %+v", item)
	}
	if err := os.Rename(dir, filepath.Join(t.TempDir(), "saved")); err != nil {
		t.Fatal(err)
	}
	if row = inspect().Projects[0]; len(row.Reconnect) != 0 || item.Blocked != "GIT_STRUCTURE_UNSUPPORTED" {
		t.Fatalf("worktree owner offered for binding: %+v %+v", row, item)
	}
	gitFixture(t, other, "worktree", "remove", filepath.Join(root, "linked"))
	row = inspect().Projects[0]
	if row.State != "missing" || !slices.Equal(row.Reconnect, []string{"other"}) {
		t.Fatalf("missing: %+v", row)
	}
	args := map[string]any{"repositoryId": id, "relativePath": "other", "expectedRemote": row.Remote, "expectedDirectoryIdentity": item.DirectoryIdentity, "expectedCommit": item.Head}
	plan, err := s.Prepare(ctx, change("repo.bind", ws, args), true)
	if err != nil || plan.Plan.State != "ready" {
		t.Fatalf("plan: %+v %v", plan.Plan, err)
	}
	if _, err = s.Apply(ctx, plan.Plan.ID, domain.ID("req"), domain.Hash(args), ws); err != nil {
		t.Fatal(err)
	}
	row = inspect().Projects[0]
	if row.State != "verified" || row.Actual != "other" || len(row.Reconnect) != 0 {
		t.Fatalf("rebound: %+v", row)
	}
	if data, err := os.ReadFile(filepath.Join(other, "draft")); err != nil || string(data) != "keep" {
		t.Fatal("draft lost")
	}
}

func TestWorkspaceLocationsReplacedFolder(t *testing.T) {
	s, dir, ws, id, _ := handoffFixture(t)
	if err := os.Rename(dir, dir+"-moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	report, err := s.WorkspaceLocations(t.Context(), ws, []string{id})
	if err != nil {
		t.Fatal(err)
	}
	row := report.Locations.Projects[0]
	if row.State != "mismatch" || len(row.Reconnect) != 0 || !slices.Contains(row.Paths, "project-moved") {
		t.Fatalf("occupied: %+v", row)
	}
}

func TestLocationPlanRejectsChangedCommit(t *testing.T) {
	s, dir, ws, id, _ := handoffFixture(t)
	moved := dir + "-moved"
	if err := os.Rename(dir, moved); err != nil {
		t.Fatal(err)
	}
	report, err := s.WorkspaceLocations(t.Context(), ws, []string{id})
	if err != nil {
		t.Fatal(err)
	}
	row := report.Locations.Projects[0]
	if !slices.Equal(row.Reconnect, []string{"project-moved"}) {
		t.Fatalf("unexpected choices %+v", row)
	}
	item := report.Locations.Checkouts["project-moved"]
	args := map[string]any{"repositoryId": id, "relativePath": "project-moved", "expectedRemote": row.Remote, "expectedDirectoryIdentity": item.DirectoryIdentity, "expectedCommit": item.Head}
	plan, err := s.Prepare(t.Context(), change("repo.bind", ws, args), true)
	if err != nil || plan.Plan.State != "ready" {
		t.Fatalf("plan: %+v %v", plan.Plan, err)
	}
	gitFixture(t, moved, "-c", "user.name=Fixture", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-m", "changed")
	_, err = s.Apply(t.Context(), plan.Plan.ID, domain.ID("req"), domain.Hash(args), ws)
	requireCode(t, err, "PLAN_STALE")
	view, err := s.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	_, local := view.Snapshot.Find(ws)
	if bindingsByID(local)[id].ActualPath != "project" {
		t.Fatal("stale plan changed binding")
	}
}

func TestLocationIncomingAdvice(t *testing.T) {
	n := 2
	p := HealthProject{Git: &ActivityRow{Incoming: &n}}
	p.recommend(healthEvidence{})
	if p.State != "review" || p.Next != "review-git" {
		t.Fatalf("incoming only: %+v", p)
	}
	p.Git.Outgoing = &n
	p.recommend(healthEvidence{})
	if p.Next != "resolve-conflict" {
		t.Fatalf("diverged: %+v", p)
	}
}
