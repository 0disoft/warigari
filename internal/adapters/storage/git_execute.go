package storage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"warigari/internal/adapters/discovery"
	"warigari/internal/adapters/fileops"
	"warigari/internal/adapters/gitclient"
	"warigari/internal/adapters/gitremote"
	"warigari/internal/domain"
)

func gitBatchOutcome(items []GitItem) string {
	succeeded := 0
	failed := false
	for _, item := range items {
		switch item.State {
		case "succeeded":
			succeeded++
		case "failed":
			failed = true
		case "cancelled":
		default:
			return "interrupted"
		}
	}
	switch {
	case succeeded == len(items):
		return "succeeded"
	case succeeded > 0:
		return "partially-succeeded"
	case failed:
		return "failed"
	default:
		return "cancelled"
	}
}

func (s *Store) runGitBatch(ctx context.Context, b GitBatch) (GitBatch, error) {
	lock := s.batchLock(b.ID)
	ok, e := lock.TryLock()
	if e != nil || !ok {
		return b, domain.Fail("STATE_LOCKED", "This Git operation is already being executed.")
	}
	defer lock.Close()
	// Cancellation can win between publishing the batch and acquiring its lease.
	id := b.ID
	e = s.locked(context.Background(), false, func(root *os.Root) error {
		var e error
		b, e = s.readGitBatch(root, b.ID)
		return e
	})
	if e != nil {
		return b, gitJournalError(id, "read the operation record before execution", e)
	}
	if b.State != "running" {
		return b, nil
	}
	// Running evidence after a lost process is never automatically replayed.
	for _, item := range b.Items {
		if item.State == "running" {
			return b, domain.Fail("INTERRUPTED", "Inspect this interrupted Git operation; retry selected items explicitly.")
		}
	}
	return s.executeGitBatch(ctx, b, func(ctx context.Context) (bool, error) {
		return s.gitCancellationRequested(ctx, b.ID)
	})
}

func gitConcurrency(args map[string]any) int {
	concurrency := 4
	if v, ok := args["concurrency"].(float64); ok {
		concurrency = int(v)
	}
	if v, ok := args["concurrency"].(int); ok {
		concurrency = v
	}
	if concurrency < 1 || concurrency > 16 {
		concurrency = 4
	}
	return concurrency
}

func (s *Store) executeGitBatch(ctx context.Context, b GitBatch, checkCancellation func(context.Context) (bool, error)) (GitBatch, error) {
	workCtx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	watchCtx, stopWatching := context.WithCancel(workCtx)
	watchDone := make(chan struct{})
	explicitStop := domain.Fail("CANCELLED", "This Git operation was explicitly stopped.")
	go func() {
		defer close(watchDone)
		watchOperationCancellation(watchCtx, cancel, checkCancellation, explicitStop)
	}()
	concurrency := gitConcurrency(b.Plan.Arguments)
	jobs := make(chan int)
	// If an item result could not be recorded, retain it for the final write.
	// Every worker owns a distinct index and finalization waits for all workers.
	unrecorded := make([]*GitItem, len(b.Items))
	var workers sync.WaitGroup
	for worker := 0; worker < concurrency; worker++ {
		workers.Go(func() {
			for i := range jobs {
				if workCtx.Err() != nil {
					continue
				}
				admitted, err := s.updateGit(context.Background(), b.ID, func(v *GitBatch) error {
					if v.Cancel {
						cancel(explicitStop)
					}
					if workCtx.Err() != nil {
						return context.Cause(workCtx)
					}
					v.Items[i].State = "running"
					return nil
				})
				if err != nil {
					cancel(gitJournalError(b.ID, "record the start of a selected item", err))
					continue
				}
				item := s.runGitItem(workCtx, admitted, i)
				_, err = s.updateGit(context.Background(), b.ID, func(v *GitBatch) error {
					v.Items[i] = gitItemResult(item, v.Cancel, context.Cause(workCtx))
					return nil
				})
				if err != nil {
					unrecorded[i] = &item
					cancel(gitJournalError(b.ID, "record the result of a selected item", err))
				}
			}
		})
	}
	for i, item := range b.Items {
		if item.State == "pending" {
			jobs <- i
		}
	}
	close(jobs)
	workers.Wait()
	stopWatching()
	<-watchDone

	cause := context.Cause(workCtx)
	result, err := s.updateGit(context.Background(), b.ID, func(v *GitBatch) error {
		for i, item := range v.Items {
			switch {
			case item.State == "running" && unrecorded[i] != nil:
				v.Items[i] = gitItemResult(*unrecorded[i], v.Cancel, cause)
			case item.State == "running":
				// A start record may be visible even if saving it returned an error.
				item.State = "interrupted"
				item.Error = gitBatchStopProblem(cause)
				v.Items[i] = item
			case item.State == "pending":
				item.State = "failed"
				item.Error = gitBatchStopProblem(cause)
				if v.Cancel || item.Error.Code == "CANCELLED" {
					item.State = "cancelled"
					item.Error = gitProblem(explicitStop)
				}
				v.Items[i] = item
			}
		}
		now := time.Now().UTC().Format(time.RFC3339Nano)
		v.Finished = &now
		v.State = gitBatchOutcome(v.Items)
		return nil
	})
	if err != nil {
		journalErr := gitJournalError(b.ID, "finalize the operation record", err)
		if cause != nil {
			problem := gitProblem(journalErr)
			return b, domain.Fail(problem.Code, gitBatchStopProblem(cause).Message+" "+problem.Message)
		}
		return b, journalErr
	}
	return result, nil
}

func gitBatchStopProblem(cause error) *domain.Diagnostic {
	if cause == nil || errors.Is(cause, context.Canceled) || errors.Is(cause, context.DeadlineExceeded) {
		return gitProblem(domain.Fail("INTERRUPTED", "The Git execution ended before the batch completed. Inspect the recorded item outcomes."))
	}
	return gitProblem(cause)
}

func gitItemResult(item GitItem, requested bool, cause error) GitItem {
	if item.State != "cancelled" {
		return item
	}
	problem := gitBatchStopProblem(cause)
	if requested || problem.Code == "CANCELLED" {
		return item
	}
	item.State = "interrupted"
	if cause == nil {
		// A subprocess deadline can elapse while the batch context is still live.
		item.Error.Code = "INTERRUPTED"
	} else {
		item.Error = problem
	}
	return item
}

func (s *Store) runGitItem(ctx context.Context, b GitBatch, i int) GitItem {
	t := b.Plan.Targets[i]
	item := GitItem{EntityID: t.Repository.ID, State: "failed"}
	fail := func(e error) GitItem {
		item.Error = gitProblem(e)
		if item.Error.Code == "CANCELLED" {
			item.State = "cancelled"
		}
		return item
	}
	if t.Error != nil {
		item.Error = t.Error
		return item
	}
	root, e := os.OpenRoot(b.Plan.Root)
	if e != nil {
		return fail(e)
	}
	defer root.Close()
	id, e := fileops.ID(root, ".")
	if e != nil || id != b.Plan.RootIdentity {
		return fail(domain.Fail("PLAN_STALE", "The workspace root identity changed."))
	}
	if b.Plan.Command == "repo.clone" {
		return s.cloneGitItem(ctx, root, b, i)
	}
	var observed discovery.Candidate
	before, e := s.inspectGitCheckout(ctx, root, t, nil, &observed)
	if e != nil {
		return fail(e)
	}
	if before.Head != t.Status.Head || domain.Hash(before.Branch) != domain.Hash(t.Status.Branch) || domain.Hash(before.Upstream) != domain.Hash(t.Status.Upstream) {
		return fail(domain.Fail("PLAN_STALE", "HEAD or upstream changed before this selected item ran."))
	}
	directory := filepath.Join(root.Name(), filepath.FromSlash(t.Path))
	verb := strings.TrimPrefix(b.Plan.Command, "repo.")
	var st gitclient.Status
	remotes := checkoutRemotes(observed)
	if (t.Route != nil) != (len(remotes) != 0) {
		return fail(domain.Fail("PLAN_STALE", "Checkout configuration changed before this selected item ran."))
	}
	if t.Route != nil {
		st, e = s.gitClient().WorkWithCheckoutRoute(ctx, directory, verb, before, *t.Route, remotes, gitremote.Key(t.Repository.GitHub, t.GitLab))
	} else {
		st, e = s.gitClient().Work(ctx, directory, verb, before)
	}
	item.Status = &st
	if e != nil {
		return fail(e)
	}
	item.State = "succeeded"
	st = s.cacheGitResult(st, t.Identity)
	return item
}

func checkoutRemotes(candidate discovery.Candidate) map[string]string {
	github, gitlab := candidate.RemoteChoices(), candidate.GitLabChoices()
	remotes := make(map[string]string, len(github)+len(gitlab))
	for _, remote := range github {
		remotes[remote.Name] = gitremote.Key(&remote.Repository, "")
	}
	for _, remote := range gitlab {
		remotes[remote.Name] = gitremote.Key(nil, remote.Project)
	}
	return remotes
}

const cloneStages = ".warigari/clones"
