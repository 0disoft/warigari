package storage

import (
	"os"
	"path/filepath"
	"testing"
	"warigari/internal/domain"
)

func TestWorkspaceUpdateReview(t *testing.T) {
	s, root, ws, _ := gitWorkspace(t)
	ctx := t.Context()
	dir := filepath.Join(root, "project")
	other := filepath.Join(t.TempDir(), "author")
	gitFixture(t, root, "clone", gitFixture(t, dir, "remote", "get-url", "origin"), other)
	publish := func() {
		gitFixture(t, other, "-c", "user.name=Author", "-c", "user.email=a@example.invalid", "commit", "--allow-empty", "-m", "new")
		gitFixture(t, other, "push", "origin", "main")
	}
	publish()
	initial := gitFixture(t, dir, "rev-parse", "HEAD")
	inspect := func(fetch bool, want string) WorkspaceUpdate {
		t.Helper()
		r, e := s.PrepareWorkspaceUpdate(ctx, ws, fetch)
		if e != nil || len(r.Projects) != 1 || r.Projects[0].State != want {
			t.Fatalf("want %s: %+v %v", want, r, e)
		}
		return r
	}
	inspect(false, "current")
	r := inspect(true, "ready")
	if gitFixture(t, dir, "rev-parse", "HEAD") != initial {
		t.Fatal("preview changed HEAD")
	}
	if _, e := s.WorkspaceUpdateResult(ctx, domain.ID("ws"), r.ID, true); e == nil {
		t.Fatal("wrong workspace accepted")
	}
	publish()
	stale, e := s.WorkspaceUpdateResult(ctx, ws, r.ID, true)
	if e != nil || stale.Projects[0].Reason != "PLAN_STALE" || gitFixture(t, dir, "rev-parse", "HEAD") != initial {
		t.Fatalf("moving tip: %+v %v", stale, e)
	}
	r = inspect(true, "ready")
	dirty := filepath.Join(dir, "untracked")
	if e = os.WriteFile(dirty, []byte("preserve"), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e = s.WorkspaceUpdateResult(ctx, ws, r.ID, true); e == nil {
		t.Fatal("accepted changed tree")
	}
	inspect(true, "dirty")
	if e = os.Remove(dirty); e != nil {
		t.Fatal(e)
	}
	r = inspect(true, "ready")
	out, e := s.WorkspaceUpdateResult(ctx, ws, r.ID, true)
	if e != nil || out.State != "complete" || len(out.Operations) != 2 || out.Projects[0].State != "updated" || gitFixture(t, dir, "rev-parse", "HEAD") != gitFixture(t, other, "rev-parse", "HEAD") {
		t.Fatalf("apply: %+v %v", out, e)
	}
	replay, e := s.WorkspaceUpdateResult(ctx, ws, r.ID, true)
	if e != nil || domain.Hash(out) != domain.Hash(replay) {
		t.Fatalf("replay: %+v %v", replay, e)
	}
	gitFixture(t, dir, "commit", "--allow-empty", "-m", "local")
	inspect(true, "ahead")
	publish()
	inspect(true, "diverged")
	gitFixture(t, dir, "checkout", "--detach")
	inspect(true, "held")
	gitFixture(t, dir, "checkout", "main")
	gitFixture(t, dir, "remote", "remove", "origin")
	if local := inspect(true, "held"); local.Projects[0].Reason != "LOCAL_ONLY" {
		t.Fatal(local)
	}

}

func TestWorkspaceUpdateCatalogGate(t *testing.T) {
	f := syncRemotes(t)
	a, root := syncDevice(t, f)
	ws, _, _ := sourceCatalog(t, a, root, f)
	connectSync(t, a)
	syncChange(t, a, "sync.upload", map[string]any{})
	current, err := a.PrepareWorkspaceUpdate(t.Context(), ws, false)
	if err != nil || current.Catalog != "current" || len(current.Projects) != 1 {
		t.Fatalf("current: %+v %v", current, err)
	}
	b, second := syncDevice(t, f)
	connectSync(t, b)
	syncChange(t, b, "sync.download", map[string]any{})
	if _, err = b.Execute(t.Context(), change("workspace.create", "", map[string]any{"name": "Remote", "root": second})); err != nil {
		t.Fatal(err)
	}
	syncChange(t, b, "sync.upload", map[string]any{})
	blocked, err := a.PrepareWorkspaceUpdate(t.Context(), ws, true)
	if err != nil || blocked.Catalog != "review" || blocked.State != "blocked" || len(blocked.Operations) != 0 || blocked.ID != "" {
		t.Fatalf("remote: %+v %v", blocked, err)
	}
}

func TestWorkspaceUpdateMissingRemoteBranch(t *testing.T) {
	s, root, ws, _ := gitWorkspace(t)
	dir := filepath.Join(root, "project")
	bare := gitFixture(t, dir, "remote", "get-url", "origin")
	gitFixture(t, bare, "update-ref", "-d", "refs/heads/main")
	before := gitFixture(t, dir, "rev-parse", "HEAD")
	r, err := s.PrepareWorkspaceUpdate(t.Context(), ws, true)
	if err != nil || len(r.Projects) != 1 || r.Projects[0].State != "failed" || r.Projects[0].Reason == "" || r.State != "complete" || gitFixture(t, dir, "rev-parse", "HEAD") != before {
		t.Fatalf("missing branch: %+v %v", r, err)
	}
}
