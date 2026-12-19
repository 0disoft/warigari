package storage

import (
	"testing"

	"warigari/internal/adapters/gitremote"
	"warigari/internal/domain"
)

func TestGitRetryKeepsCloneOptionsForSelectedFailures(t *testing.T) {
	ctx := t.Context()
	remote := syncRemotes(t)
	remote.FailClone = true
	s, _, workspace, ids := cloneParentFixture(t, remote)
	p, err := s.GitPrepare(ctx, change("repo.clone", workspace, map[string]any{
		"all": true, "transport": "ssh", "concurrency": 1,
	}), true)
	if err != nil {
		t.Fatal(err)
	}
	batch, err := s.GitApply(ctx, p, domain.ID("req"), domain.Hash("clone all"))
	if err != nil || len(batch.Items) != 3 {
		t.Fatal(batch.Items, err)
	}
	for _, item := range batch.Items {
		if item.State != "failed" {
			t.Fatal(item)
		}
	}
	retry, err := s.GitRetry(ctx, batch.ID, ids[:1], domain.ID("req"), domain.Hash("retry first"), true)
	if err != nil || len(retry.Targets) != 1 || retry.Targets[0].Repository.ID != ids[0] || retry.Targets[0].Error != nil {
		t.Fatal(retry.Targets, err)
	}
	target := retry.Targets[0]
	if url := gitremote.CloneURL(target.Repository.GitHub, target.GitLab, argString(retry.Arguments, "transport")); url != "git@github.com:developer/project.git" {
		t.Errorf("retry changed SSH clone URL to %q", url)
	}
	if got := gitConcurrency(retry.Arguments); got != 1 {
		t.Errorf("retry changed concurrency to %d", got)
	}
}
