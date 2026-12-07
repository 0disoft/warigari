package storage

import (
	"context"
	"os"
	"slices"
	"strings"
	syncatomic "sync/atomic"
	"syscall"
	"testing"
	"time"
	"warigari/internal/adapters/gitclient"
	"warigari/internal/domain"
)

func TestGitBatchCancellationKeepsRecordedCauseAndDoesNotReplay(t *testing.T) {
	for _, scenario := range []struct {
		name  string
		state string
		code  string
	}{
		{"transient journal failure", "succeeded", ""},
		{"persistent journal failure", "interrupted", "IO_FAILED"},
		{"caller disconnected", "interrupted", "INTERRUPTED"},
		{"subprocess deadline", "interrupted", "INTERRUPTED"},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			s, _, workspace, repository := gitWorkspace(t)
			ctx, deadline := context.WithTimeout(t.Context(), 15*time.Second)
			defer deadline()
			plan, err := s.GitPrepare(ctx, change("repo.fetch", workspace, map[string]any{"repositoryIds": []string{repository}}), true)
			if err != nil {
				t.Fatal(err)
			}
			batch := GitBatch{
				Format: "warigari.git-batch", Version: 1, ID: gitOperationID(plan.Plan.ID), DeviceID: plan.Plan.DeviceID,
				Plan: plan, RequestID: domain.ID("req"), Digest: domain.Hash(scenario.name),
				State: "running", Started: time.Now().UTC().Format(time.RFC3339Nano),
				Items: []GitItem{{EntityID: repository, State: "pending"}},
			}
			if err := s.locked(ctx, true, func(root *os.Root) error { return s.saveGit(root, batch) }); err != nil {
				t.Fatal(err)
			}
			started := make(chan struct{})
			resume := make(chan struct{})
			var fetches syncatomic.Int32
			var polls int
			work, disconnect := context.WithCancel(ctx)
			defer disconnect()
			s.Git = &gitclient.Client{Run: func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
				if !slices.Contains(args, "fetch") {
					return gitclient.Execute(ctx, tool, dir, args...)
				}
				if fetches.Add(1) == 1 {
					close(started)
				}
				switch scenario.name {
				case "caller disconnected":
					disconnect()
				case "subprocess deadline":
					return nil, domain.Fail("CANCELLED", "The subprocess reached its two-minute limit.")
				}
				select {
				case <-ctx.Done():
					return nil, domain.Fail("CANCELLED", "The fetch stopped.")
				case <-resume:
					return gitclient.Execute(ctx, tool, dir, args...)
				}
			}}
			readFailure := gitJournalError(batch.ID, "read the cancellation flag", &os.PathError{
				Op: "open", Path: "private-path", Err: syscall.EACCES,
			})
			got, err := s.executeGitBatch(work, batch, func(context.Context) (bool, error) {
				select {
				case <-started:
				default:
					return false, nil
				}
				polls++
				if scenario.name == "persistent journal failure" || polls == 1 {
					return false, readFailure
				}
				if polls == 2 {
					close(resume)
				}
				return false, nil
			})
			if err != nil || got.State != scenario.state || got.Items[0].State != scenario.state || got.Finished == nil {
				t.Fatalf("expected %s with a finished journal, got %s, items %+v: %v", scenario.state, got.State, got.Items, err)
			}
			problem := got.Items[0].Error
			if scenario.code == "" {
				if problem != nil || polls < 2 {
					t.Fatalf("transient failure did not recover: polls=%d, problem=%+v", polls, problem)
				}
			} else if problem == nil || problem.Code != scenario.code {
				t.Fatalf("expected %s, got %+v", scenario.code, problem)
			}
			if scenario.name == "persistent journal failure" && (polls != 3 || problem.Message != readFailure.Error() ||
				!strings.Contains(problem.Message, syscall.EACCES.Error()) || strings.Contains(problem.Message, "private-path")) {
				t.Fatalf("expected the underlying read error without its path after three checks, got %+v (polls=%d)", problem, polls)
			}
			if scenario.name == "subprocess deadline" && !strings.Contains(problem.Message, "two-minute limit") {
				t.Fatalf("subprocess deadline was lost: %+v", problem)
			}
			rows, err := s.GitOperations(ctx, batch.ID, "show")
			if err != nil || len(rows) != 1 || domain.Hash(rows[0]) != domain.Hash(got) {
				t.Fatalf("recorded outcome changed: states=%v err=%v", len(rows), err)
			}
			replayed, err := s.GitApply(ctx, plan, batch.RequestID, batch.Digest)
			if err != nil || domain.Hash(replayed) != domain.Hash(got) || fetches.Load() != 1 {
				t.Fatalf("reusing an execution ID must return the existing outcome: %s, calls=%d, err=%v", replayed.State, fetches.Load(), err)
			}
		})
	}
}
