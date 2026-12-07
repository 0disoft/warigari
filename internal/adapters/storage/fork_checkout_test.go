package storage

import (
	"context"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"warigari/internal/adapters/discovery"
	"warigari/internal/adapters/gitclient"
	"warigari/internal/domain"
)

func TestForkCheckoutRegistrationAndVerifiedGitRoutes(t *testing.T) {
	ctx := context.Background()
	s, root, workspace := registeredFixture(t)
	dir := filepath.Join(root, "fork")
	initRepository(t, dir)
	gitFixture(t, dir, "config", "user.name", "Fixture")
	gitFixture(t, dir, "config", "user.email", "fixture@example.invalid")
	gitFixture(t, dir, "commit", "--allow-empty", "-m", "initial")
	base := gitFixture(t, dir, "rev-parse", "HEAD")
	const forkURL = "https://github.com/developer/fork.git"
	const originalURL = "https://github.com/original/project.git"
	fork := filepath.Join(t.TempDir(), "fork.git")
	original := filepath.Join(t.TempDir(), "original.git")
	gitFixture(t, dir, "clone", "--bare", ".", fork)
	gitFixture(t, dir, "clone", "--bare", ".", original)
	gitFixture(t, dir, "remote", "add", "origin", forkURL)
	gitFixture(t, dir, "remote", "add", "upstream", originalURL)
	gitFixture(t, dir, "update-ref", "refs/remotes/upstream/main", base)
	gitFixture(t, dir, "branch", "--set-upstream-to=upstream/main")
	gitFixture(t, dir, "config", "branch.main.pushRemote", "origin")
	dirty := filepath.Join(dir, "uncommitted.txt")
	if err := os.WriteFile(dirty, []byte("preserve"), 0600); err != nil {
		t.Fatal(err)
	}

	report, err := s.Scan(ctx, workspace, discovery.Options{})
	if err != nil {
		t.Fatal(err)
	}
	candidate := selected(t, report, "fork")
	registration := change("scan.register", workspace, map[string]any{"scanId": report.ID, "candidateIds": []string{candidate.ID}})
	if _, err := s.Execute(ctx, registration); err == nil {
		t.Fatal("an ambiguous checkout was registered without approval")
	}
	registration.Arguments["remoteChoices"] = map[string]string{candidate.ID: "origin"}
	plan, err := s.Prepare(ctx, registration, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Apply(ctx, plan.Plan.ID, domain.ID("req"), domain.Hash("register a fork")); err != nil {
		t.Fatal(err)
	}
	view, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	w, local := view.Snapshot.Find(workspace)
	repo := w.Repositories[0]
	if repo.GitHub == nil || repo.GitHub.Owner != "developer" || binding(local, repo.ID).ActualPath != "fork" ||
		gitFixture(t, dir, "rev-parse", "HEAD") != base || gitFixture(t, dir, "remote", "get-url", "upstream") != originalURL {
		t.Fatal("registration changed the checkout or selected the wrong identity")
	}

	gitFixture(t, dir, "commit", "--allow-empty", "-m", "fork divergence")
	head := gitFixture(t, dir, "rev-parse", "HEAD")
	transportCalls := []string{}
	s.Git = &gitclient.Client{Run: func(ctx context.Context, tool, directory string, args ...string) ([]byte, error) {
		// Route GitHub-shaped fixture commands to local bare repositories only.
		// URL inspection still sees the real checkout configuration.
		if slices.Contains(args, "fetch") || slices.Contains(args, "push") {
			separator := slices.Index(args, "--")
			if separator == -1 || len(args) <= separator+1 {
				t.Errorf("transport is missing an explicit destination: %v", args)
				return nil, domain.Fail("GIT_FAILED", "The test transport requires a named remote.")
			}
			transportCalls = append(transportCalls, args[separator+1])
			args = append([]string{"-c", fixtureRewrite(fork, forkURL), "-c", fixtureRewrite(original, originalURL)}, args...)
		}
		return gitclient.Execute(ctx, tool, directory, args...)
	}}

	work := func(command string) GitPlan {
		t.Helper()
		p, err := s.GitPrepare(ctx, change(command, workspace, map[string]any{"repositoryIds": []string{repo.ID}}), true)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := work("repo.push")
	route := p.Targets[0].Route
	if route == nil || route.ReadRemote != "upstream" || route.PushRemote != "origin" || route.PushRef != "refs/heads/main" {
		t.Fatalf("push preview did not separate read and write destinations: %+v", p.Targets[0])
	}
	batch, err := s.GitApply(ctx, p, domain.ID("req"), domain.Hash(p.Plan.ID))
	if err != nil || batch.State != "succeeded" || !slices.Equal(transportCalls, []string{"upstream", "origin"}) {
		t.Fatalf("wrong fork push outcome: %+v, %v, calls=%v", batch.Items, err, transportCalls)
	}
	if gitFixture(t, fork, "rev-parse", "main") != head || gitFixture(t, original, "rev-parse", "main") != base {
		t.Fatal("the push did not update only the fork")
	}
	if contents, err := os.ReadFile(dirty); err != nil || string(contents) != "preserve" {
		t.Fatal("local changes were lost", err)
	}

	p = work("repo.push")
	gitFixture(t, dir, "remote", "set-url", "--push", "origin", originalURL)
	if _, err := s.GitApply(ctx, p, domain.ID("req"), domain.Hash(p.Plan.ID)); err == nil {
		t.Fatal("a push route changed after review without invalidating the plan")
	}
	p = work("repo.push")
	if problem := p.Targets[0].Error; problem == nil || problem.Code != "BINDING_AMBIGUOUS" || len(transportCalls) != 2 {
		t.Fatalf("the original was not blocked as a push destination: %+v, %v", problem, transportCalls)
	}
}

func fixtureRewrite(path, remote string) string {
	path = filepath.ToSlash(path)
	if runtime.GOOS == "windows" && !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	address := url.URL{Scheme: "file", Path: path}
	return "url." + address.String() + ".insteadOf=" + remote
}
