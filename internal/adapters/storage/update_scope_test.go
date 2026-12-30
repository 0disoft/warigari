package storage

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"warigari/internal/domain"
)

func TestScopeCoverageAndLostBindings(t *testing.T) {
	s, ws, _ := updateCheckouts(t, 11)
	v, err := s.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	w, l := v.Snapshot.Find(ws)
	root, err := os.OpenRoot(l.Root)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	data, err := os.OpenRoot(s.Directory)
	if err != nil {
		t.Fatal(err)
	}
	defer data.Close()
	for n := 11; n < 194; n++ {
		w.Repositories = append(w.Repositories, domain.Repository{ID: domain.ID("repo"), DirectoryName: fmt.Sprintf("new-%03d", n)})
	}
	var p placementPolicy
	check := func(linked, unlinked, excluded, review int) UpdateScope {
		t.Helper()
		r, e := s.classifyScope(t.Context(), data, root, w, l, p)
		if e != nil || r.Total != 194 || len(r.Projects) != 194 || r.Linked != linked || r.Unlinked != unlinked || r.Excluded != excluded || r.Review != review || r.Total != r.Linked+r.Unlinked+r.Excluded+r.Review {
			t.Fatalf("scope %d/%d/%d/%d: %v", r.Linked, r.Unlinked, r.Excluded, r.Review, e)
		}
		for i, row := range r.Projects {
			if row.ID != w.Repositories[i].ID {
				t.Fatal("changed repository order")
			}
		}
		if err := s.Validator.CheckTyped("update-scope", r, nil); err != nil {
			t.Fatal(err)
		}
		return r
	}
	check(11, 183, 0, 0)
	p.Excluded = []exclusion{{ws, w.Repositories[11].ID}, {ws, w.Repositories[0].ID}}
	binding(l, w.Repositories[0].ID).Orphaned = true
	binding(l, w.Repositories[1].ID).DirectoryIdentity = nil
	b := binding(l, w.Repositories[2].ID)
	if err := root.Rename(b.ActualPath, "moved"); err != nil {
		t.Fatal(err)
	}
	if err := root.Mkdir(b.ActualPath, 0700); err != nil {
		t.Fatal(err)
	}
	r := check(8, 182, 1, 3)
	if r.Projects[11].State != "excluded" {
		t.Fatal("wrong device exclusion")
	}
	for _, row := range r.Projects[:3] {
		if row.State != "review" || row.Reason != "unverified" {
			t.Fatal(row)
		}
	}
}

func TestScopeGitHoldsAndRecovery(t *testing.T) {
	s, dir, ws, id, _ := handoffFixture(t)
	ctx := t.Context()
	check := func(reason string) {
		t.Helper()
		r, err := s.WorkspaceUpdateScope(ctx, ws)
		if err != nil || r.Total != 1 || len(r.Projects) != 1 || r.Projects[0].ID != id || r.Projects[0].Reason != reason {
			t.Fatalf("want %q: %+v %v", reason, r, err)
		}
		if reason == "" && r.Linked != 1 || reason != "" && r.Review != 1 {
			t.Fatal(r)
		}
	}
	check("")
	marker := filepath.Join(dir, ".git", "worktrees")
	if err := os.Mkdir(marker, 0700); err != nil {
		t.Fatal(err)
	}
	check("layout")
	blocked := func() {
		t.Helper()
		r, err := s.PrepareWorkspaceUpdate(ctx, ws, false)
		if err != nil || len(r.Projects) != 1 || r.Projects[0].State != "held" || r.Projects[0].Reason != "GIT_IN_PROGRESS" {
			t.Fatal(r, err)
		}
	}
	blocked()
	lock := filepath.Join(dir, ".git", "index.lock")
	if err := os.WriteFile(lock, nil, 0600); err != nil {
		t.Fatal(err)
	}
	check("operation")
	blocked()
	if err := os.Remove(lock); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(marker); err != nil {
		t.Fatal(err)
	}
	gitFixture(t, dir, "remote", "set-url", "origin", "https://github.com/fixture/other.git")
	check("unverified")
	if err := os.Rename(dir, dir+"-moved"); err != nil {
		t.Fatal(err)
	}
	check("missing")
}
