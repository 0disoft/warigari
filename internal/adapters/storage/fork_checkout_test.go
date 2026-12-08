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
	"warigari/internal/adapters/gitremote"
	"warigari/internal/domain"
)

func TestForkCheckoutRegistrationAndVerifiedGitRoutes(t *testing.T) {
	for _, test := range []struct {
		name, forkURL, originalURL string
	}{
		{"GitHub", "https://github.com/developer/fork.git", "https://github.com/original/project.git"},
		{"GitLab", "https://gitlab.com/developer/team/fork.git", "https://gitlab.com/original/team/project.git"},
		{"mixed", "https://gitlab.com/developer/team/fork.git", "https://github.com/original/project.git"},
	} {
		t.Run(test.name, func(t *testing.T) { assertForkGitRoutes(t, test.forkURL, test.originalURL) })
	}
}

func assertForkGitRoutes(t *testing.T, forkURL, originalURL string) {
	t.Helper()
	ctx := context.Background()
	s, root, workspace := registeredFixture(t)
	dir := filepath.Join(root, "fork")
	initRepository(t, dir)
	gitFixture(t, dir, "config", "user.name", "Fixture")
	gitFixture(t, dir, "config", "user.email", "fixture@example.invalid")
	gitFixture(t, dir, "commit", "--allow-empty", "-m", "initial")
	base := gitFixture(t, dir, "rev-parse", "HEAD")
	gitlab := gitremote.GitLabIdentity(forkURL)
	fork := filepath.Join(t.TempDir(), "fork.git")
	original := filepath.Join(t.TempDir(), "original.git")
	gitFixture(t, dir, "clone", "--bare", ".", fork)
	gitFixture(t, dir, "clone", "--bare", ".", original)
	gitFixture(t, dir, "remote", "add", "origin", forkURL)
	gitFixture(t, dir, "remote", "add", "upstream", originalURL)
	readBranch := "main"
	if gitlab != "" {
		readBranch = "stable"
		gitFixture(t, original, "update-ref", "refs/heads/"+readBranch, base)
		gitFixture(t, dir, "config", "remote.pushDefault", "origin")
	} else {
		gitFixture(t, dir, "config", "branch.main.pushRemote", "origin")
	}
	gitFixture(t, dir, "update-ref", "refs/remotes/upstream/"+readBranch, base)
	gitFixture(t, dir, "branch", "--set-upstream-to=upstream/"+readBranch)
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
	if binding(local, repo.ID).ActualPath != "fork" ||
		gitFixture(t, dir, "rev-parse", "HEAD") != base || gitFixture(t, dir, "remote", "get-url", "upstream") != originalURL {
		t.Fatal("registration changed the checkout or selected the wrong identity")
	}
	if gitlab == "" {
		if repo.GitHub == nil || repo.GitHub.Owner != "developer" {
			t.Fatal("registration lost the approved GitHub fork")
		}
	} else {
		mapping, err := s.GitLabProject(ctx, workspace, repo.ID, nil, nil)
		if err != nil || repo.GitHub != nil || mapping.Project != gitlab {
			t.Fatalf("registration lost the approved GitLab fork: %+v %v", mapping, err)
		}
	}

	gitFixture(t, dir, "commit", "--allow-empty", "-m", "fork divergence")
	head := gitFixture(t, dir, "rev-parse", "HEAD")
	transportCalls := []string{}
	s.Git = &gitclient.Client{Run: func(ctx context.Context, tool, directory string, args ...string) ([]byte, error) {
		// Route fixture transport to local bare repositories only.
		// URL inspection still sees the real checkout configuration.
		if slices.Contains(args, "fetch") || slices.Contains(args, "pull") || slices.Contains(args, "push") {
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
	if gitlab != "" {
		if err := os.Remove(dirty); err != nil {
			t.Fatal(err)
		}
		for _, command := range []string{"repo.fetch", "repo.pull"} {
			transportCalls = nil
			readPlan := work(command)
			route := readPlan.Targets[0].Route
			if route == nil || route.ReadRemote != "upstream" || route.PushRemote != "" {
				t.Fatalf("incorrect read preview: %+v", readPlan.Targets[0])
			}
			batch, err := s.GitApply(ctx, readPlan, domain.ID("req"), domain.Hash(readPlan.Plan.ID))
			want := []string{"upstream"}
			if command == "repo.pull" {
				want = append(want, "upstream")
			}
			if err != nil || batch.State != "succeeded" || !slices.Equal(transportCalls, want) {
				t.Fatalf("%s did not read exclusively from upstream: %+v, %v, calls=%v", command, batch.Items, err, transportCalls)
			}
		}
		transportCalls = nil
		if err := os.WriteFile(dirty, []byte("preserve"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	p := work("repo.push")
	route := p.Targets[0].Route
	if route == nil || route.ReadRemote != "upstream" || route.PushRemote != "origin" || route.PushRef != "refs/heads/main" ||
		route.ReadRepository != gitremote.Key(gitremote.GitHubIdentity(originalURL), gitremote.GitLabIdentity(originalURL)) ||
		route.PushRepository != gitremote.Key(gitremote.GitHubIdentity(forkURL), gitlab) {
		t.Fatalf("push preview did not separate read and write destinations: %+v", p.Targets[0])
	}
	batch, err := s.GitApply(ctx, p, domain.ID("req"), domain.Hash(p.Plan.ID))
	if err != nil || batch.State != "succeeded" || !slices.Equal(transportCalls, []string{"upstream", "origin"}) {
		t.Fatalf("wrong fork push outcome: %+v, %v, calls=%v", batch.Items, err, transportCalls)
	}
	if gitFixture(t, fork, "rev-parse", "main") != head || gitFixture(t, original, "rev-parse", readBranch) != base {
		t.Fatal("the push did not update only the fork")
	}
	if contents, err := os.ReadFile(dirty); err != nil || string(contents) != "preserve" {
		t.Fatal("local changes were lost", err)
	}

	p = work("repo.push")
	if gitlab != "" {
		gitFixture(t, dir, "branch", "-m", "renamed")
		_, err := s.GitApply(ctx, p, domain.ID("req"), domain.Hash(p.Plan.ID))
		requireCode(t, err, "PLAN_STALE")
		gitFixture(t, dir, "branch", "-m", "main")
		p = work("repo.push")
	}
	gitFixture(t, dir, "remote", "set-url", "--push", "origin", originalURL)
	_, err = s.GitApply(ctx, p, domain.ID("req"), domain.Hash(p.Plan.ID))
	requireCode(t, err, "PLAN_STALE")
	p = work("repo.push")
	if problem := p.Targets[0].Error; problem == nil || problem.Code != "BINDING_AMBIGUOUS" || len(transportCalls) != 2 {
		t.Fatalf("the original was not blocked as a push destination: %+v, %v", problem, transportCalls)
	}

	gitFixture(t, dir, "remote", "set-url", "--push", "origin", forkURL)
	p = work("repo.push")
	gitFixture(t, dir, "config", "--local", "core.worktree", ".")
	_, err = s.GitApply(ctx, p, domain.ID("req"), domain.Hash(p.Plan.ID))
	requireCode(t, err, "PLAN_STALE")
	blocked := work("repo.push").Targets[0]
	if blocked.Status.RepositoryID != repo.ID || blocked.Error == nil ||
		blocked.Error.Code != "GIT_STRUCTURE_UNSUPPORTED" || len(transportCalls) != 2 {
		t.Fatalf("an unverifiable checkout lost its blocked plan identity: %+v, %+v", blocked.Status, blocked.Error)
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
