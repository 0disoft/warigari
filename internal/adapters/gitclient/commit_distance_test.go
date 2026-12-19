package gitclient

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompareLocalCommits(t *testing.T) {
	dir := t.TempDir()
	fixtureGit(t, dir, "init", "--initial-branch=main")
	commit := func(name string) string {
		fixtureGit(t, dir, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--allow-empty", "-m", name)
		return fixtureGit(t, dir, "rev-parse", "HEAD")
	}
	base := commit("base")
	saved := commit("saved")
	fixtureGit(t, dir, "checkout", "-b", "local", base)
	commit("first")
	head := commit("second")
	client := New()
	for _, tc := range []struct {
		local, pin, want string
		left, right      int
	}{
		{base, base, "same", 0, 0}, {head, base, "ahead", 2, 0}, {base, saved, "behind", 0, 1}, {head, saved, "diverged", 2, 1},
	} {
		d := client.CompareLocalCommits(t.Context(), dir, tc.local, tc.pin)
		if d.Relation != tc.want || d.LocalOnly == nil || *d.LocalOnly != tc.left || d.SavedOnly == nil || *d.SavedOnly != tc.right {
			t.Errorf("want %+v got %+v", tc, d)
		}
	}
	unknown := func(pin string) {
		t.Helper()
		d := client.CompareLocalCommits(t.Context(), dir, head, pin)
		if d.Relation != "unknown" || d.LocalOnly != nil || d.SavedOnly != nil {
			t.Errorf("incomplete history: %+v", d)
		}
	}
	unknown(strings.Repeat("a", 40))
	unknown("main")
	if err := os.WriteFile(filepath.Join(dir, ".git", "shallow"), []byte(base+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	unknown(saved)
	if got := fixtureGit(t, dir, "rev-parse", "HEAD"); got != head {
		t.Fatal("comparison changed HEAD")
	}
}

func TestCompareLocalCommitsDisablesLazyFetch(t *testing.T) {
	client := &Client{Run: func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
		if ctx.Value(localStatusContextKey{}) != true {
			t.Fatal("history inspection must stay local")
		}
		if args[len(args)-1] == "--is-shallow-repository" {
			return []byte("false"), nil
		}
		return []byte("malformed"), nil
	}}
	d := client.CompareLocalCommits(t.Context(), t.TempDir(), strings.Repeat("a", 40), strings.Repeat("b", 40))
	if d.Relation != "unknown" || d.LocalOnly != nil || d.SavedOnly != nil {
		t.Fatalf("invalid count: %+v", d)
	}
}
