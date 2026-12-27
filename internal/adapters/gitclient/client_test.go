package gitclient

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"warigari/internal/domain"
)

func fixtureGit(t *testing.T, directory string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = directory
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "GIT_") {
			cmd.Env = append(cmd.Env, e)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1")
	out, e := cmd.CombinedOutput()
	if e != nil {
		t.Fatalf("fixture Git: %v %s", e, out)
	}
	return strings.TrimSpace(string(out))
}
func TestRealPullPushDirtyDivergenceAndUnknown(t *testing.T) {
	base := t.TempDir()
	remote := filepath.Join(base, "remote.git")
	a := filepath.Join(base, "a")
	b := filepath.Join(base, "b")
	fixtureGit(t, base, "init", "--bare", "--initial-branch=main", remote)
	fixtureGit(t, base, "clone", remote, a)
	fixtureGit(t, a, "config", "user.name", "Fixture")
	fixtureGit(t, a, "config", "user.email", "fixture@example.invalid")
	_ = os.WriteFile(filepath.Join(a, "readme"), []byte("one"), 0600)
	fixtureGit(t, a, "add", ".")
	fixtureGit(t, a, "commit", "-m", "one")
	fixtureGit(t, a, "push", "-u", "origin", "main")
	fixtureGit(t, base, "clone", remote, b)
	fixtureGit(t, b, "config", "user.name", "Fixture")
	fixtureGit(t, b, "config", "user.email", "fixture@example.invalid")
	for _, setting := range []string{"pull.rebase", "pull.autostash", "merge.autostash", "rebase.autostash"} {
		fixtureGit(t, a, "config", setting, "true")
	}
	client := New()
	ctx := context.Background()
	st, e := client.Status(ctx, a, "repo_fixture", nil)
	if e != nil || st.State != "stale" || *st.Incoming != 0 {
		t.Fatal(st, e)
	}
	_ = os.WriteFile(filepath.Join(b, "readme"), []byte("two"), 0600)
	fixtureGit(t, b, "add", ".")
	fixtureGit(t, b, "commit", "-m", "two")
	fixtureGit(t, b, "push")
	st, e = client.Work(ctx, a, "fetch", st)
	if e != nil || *st.Incoming != 1 || st.State != "fresh" {
		t.Fatal(st, e)
	}
	_ = os.WriteFile(filepath.Join(a, "untracked"), []byte("preserve"), 0600)
	st, _ = client.Status(ctx, a, "repo_fixture", nil)
	_, e = client.Work(ctx, a, "pull", st)
	var f *domain.Fault
	if !errors.As(e, &f) || f.Code != "GIT_DIRTY" {
		t.Fatal("dirty pull was accepted", e)
	}
	_ = os.Remove(filepath.Join(a, "untracked"))
	st, _ = client.Status(ctx, a, "repo_fixture", nil)
	st, e = client.Work(ctx, a, "pull", st)
	if e != nil || *st.Incoming != 0 {
		t.Fatal(st, e)
	}
	_ = os.WriteFile(filepath.Join(a, "outgoing"), []byte("local"), 0600)
	fixtureGit(t, a, "add", ".")
	fixtureGit(t, a, "commit", "-m", "outgoing")
	st, _ = client.Status(ctx, a, "repo_fixture", nil)
	if *st.Outgoing != 1 {
		t.Fatal(st)
	}
	st, e = client.Work(ctx, a, "push", st)
	if e != nil || *st.Outgoing != 0 {
		t.Fatal(st, e)
	}
	_ = os.WriteFile(filepath.Join(a, "local"), []byte("local"), 0600)
	fixtureGit(t, a, "add", ".")
	fixtureGit(t, a, "commit", "-m", "local")
	_ = os.WriteFile(filepath.Join(b, "remote"), []byte("remote"), 0600)
	fixtureGit(t, b, "pull", "--ff-only")
	fixtureGit(t, b, "add", ".")
	fixtureGit(t, b, "commit", "-m", "remote")
	fixtureGit(t, b, "push")
	st, _ = client.Status(ctx, a, "repo_fixture", nil)
	_, e = client.Work(ctx, a, "pull", st)
	if !errors.As(e, &f) || f.Code != "GIT_DIVERGED" {
		t.Fatal("divergence accepted", e)
	}
	fixtureGit(t, a, "checkout", "--detach")
	st, e = client.Status(ctx, a, "repo_fixture", nil)
	if e == nil || st.Incoming != nil || st.Branch != nil || st.State != "unavailable" {
		t.Fatal("detached was reported as zero", st, e)
	}
	fixtureGit(t, a, "checkout", "main")
	fixtureGit(t, a, "branch", "--unset-upstream")
	st, e = client.Status(ctx, a, "repo_fixture", nil)
	if e == nil || st.Outgoing != nil || st.Upstream != nil {
		t.Fatal("missing upstream reported as zero", st, e)
	}
}
func TestSafeArgumentsAndAccountRedaction(t *testing.T) {
	ctx := context.Background()
	calls := [][]string{}
	c := &Client{Run: func(_ context.Context, tool, dir string, args ...string) ([]byte, error) {
		calls = append(calls, args)
		if tool == "gh" {
			return []byte(`{"hosts":{"github.com":[{"login":"developer","active":true,"state":"success","tokenSource":"keyring","token":"TOP_SECRET"}]}}`), nil
		}
		return nil, nil
	}}
	accounts, e := c.Accounts(ctx)
	if e != nil || len(accounts) != 1 || accounts[0].Storage != "keyring" {
		t.Fatal(accounts, e)
	}
	_, e = c.Active(ctx, "different")
	var f *domain.Fault
	if !errors.As(e, &f) || f.Code != "ACCOUNT_CHANGED" {
		t.Fatal(e)
	}
	_, _ = c.Git(ctx, "", "version")
	joined := strings.Join(calls[len(calls)-1], " ")
	for _, required := range []string{"pull.rebase=false", "pull.ff=only", "pull.autostash=false", "merge.autostash=false", "rebase.autostash=false"} {
		if !strings.Contains(joined, required) {
			t.Fatal("unsafe Git defaults", joined)
		}
	}
}

func TestFetchFreshnessWindow(t *testing.T) {
	now := time.Now()
	for _, test := range []struct {
		offset time.Duration
		want   string
	}{
		{-time.Minute, "fresh"},
		{-6 * time.Minute, "stale"},
		{time.Hour, "stale"},
	} {
		stamp := now.Add(test.offset).UTC().Format(time.RFC3339Nano)
		got := (Status{}).WithFetchTime(&stamp)
		if got.State != test.want || got.FetchedAt == nil || *got.FetchedAt != stamp {
			t.Errorf("fetch at offset %v: got %+v, want %s with original timestamp", test.offset, got, test.want)
		}
	}
}

func TestStatusPreservesUnicodeBranchSuffix(t *testing.T) {
	const branch = "topic\u3000"
	if !ValidBranchName(branch) {
		t.Fatal("expected literal branch name")
	}
	base := t.TempDir()
	remote := filepath.Join(base, "remote.git")
	dir := filepath.Join(base, "checkout")
	fixtureGit(t, base, "init", "--bare", "--initial-branch=main", remote)
	fixtureGit(t, base, "clone", remote, dir)
	fixtureGit(t, dir, "checkout", "-b", branch)
	fixtureGit(t, dir, "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-m", "initial")
	fixtureGit(t, dir, "push", "-u", "origin", branch)
	status, err := New().Status(t.Context(), dir, "repo_fixture", nil)
	if err != nil || status.Branch == nil || *status.Branch != branch || status.Upstream == nil || *status.Upstream != "origin/"+branch || status.MergeRef != "refs/heads/"+branch {
		t.Fatalf("expected exact tracking names for %q, got %+v: %v", branch, status, err)
	}
}

func upstreamFixture(t *testing.T) (string, string) {
	t.Helper()
	base := t.TempDir()
	remote, dir := filepath.Join(base, "remote.git"), filepath.Join(base, "checkout")
	fixtureGit(t, base, "init", "--bare", "--initial-branch=main", remote)
	fixtureGit(t, base, "clone", remote, dir)
	fixtureGit(t, dir, "config", "user.name", "Fixture")
	fixtureGit(t, dir, "config", "user.email", "fixture@example.invalid")
	fixtureGit(t, dir, "commit", "--allow-empty", "-m", "base")
	fixtureGit(t, dir, "push", "-u", "origin", "main")
	return dir, remote
}

func TestWorkUsesTheUpstreamShownForMultipleMergeRefs(t *testing.T) {
	dir, remote := upstreamFixture(t)
	base := fixtureGit(t, dir, "rev-parse", "HEAD")
	other := fixtureGit(t, dir, "commit-tree", "HEAD^{tree}", "-p", base, "-m", "other")
	fixtureGit(t, dir, "push", "origin", other+":refs/heads/other")
	fixtureGit(t, dir, "config", "--add", "branch.main.merge", "refs/heads/other")
	c := New()
	st, err := c.Status(t.Context(), dir, "repo_fixture", nil)
	if err != nil || st.Upstream == nil || *st.Upstream != "origin/main" || st.Incoming == nil || *st.Incoming != 0 {
		t.Fatal(st, err)
	}
	pulled, err := c.Work(t.Context(), dir, "pull", st)
	if err != nil || pulled.Head != base || st.MergeRef != "refs/heads/main" {
		t.Fatalf("pull followed %q for %s: HEAD=%s want %s, err=%v", st.MergeRef, *st.Upstream, pulled.Head, base, err)
	}
	fixtureGit(t, dir, "commit", "--allow-empty", "-m", "local")
	st, err = c.Status(t.Context(), dir, "repo_fixture", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.Work(t.Context(), dir, "push", st); err != nil {
		t.Fatal(err)
	}
	if fixtureGit(t, remote, "rev-parse", "refs/heads/main") != st.Head ||
		fixtureGit(t, remote, "rev-parse", "refs/heads/other") != other {
		t.Fatal("push changed the wrong remote branch")
	}
}

func TestFetchRequiresLiveUpstreamAndKeepsOtherTrackingRefs(t *testing.T) {
	dir, remote := upstreamFixture(t)
	fixtureGit(t, dir, "config", "fetch.prune", "false")
	base := fixtureGit(t, dir, "rev-parse", "HEAD")
	fixtureGit(t, remote, "update-ref", "refs/heads/other", base)
	c := New()
	before, err := c.Status(t.Context(), dir, "repo_fixture", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = c.Work(t.Context(), dir, "fetch", before); err != nil {
		t.Fatal(err)
	}
	if fixtureGit(t, dir, "rev-parse", "refs/remotes/origin/other") != base {
		t.Fatal("configured remote fetch scope changed")
	}
	fixtureGit(t, remote, "update-ref", "-d", "refs/heads/main")
	before, err = c.Status(t.Context(), dir, "repo_fixture", nil)
	if err != nil || before.Upstream == nil || *before.Upstream != "origin/main" {
		t.Fatal("expected a retained tracking ref", before, err)
	}
	got, err := c.Work(t.Context(), dir, "fetch", before)
	if err == nil || got.State == "fresh" || got.FetchedAt != nil {
		t.Fatalf("deleted upstream treated as verified: %+v, err=%v", got, err)
	}
	if fixtureGit(t, dir, "rev-parse", "refs/remotes/origin/main") != base {
		t.Fatal("verification pruned the local tracking ref")
	}
}
