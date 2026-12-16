package storage

import (
	"errors"
	"testing"
	"warigari/internal/domain"
)

func TestSetupTransition(t *testing.T) {
	for _, c := range []struct {
		n    int
		err  error
		want string
	}{{1, nil, "waiting"}, {2, nil, "failed"}, {1, errors.New("stop"), "failed"}} {
		b := finishSetupBatch(SetupBatch{IDs: []string{"a", "b", "c"}, Done: 1}, []GitItem{{State: "succeeded"}}, c.n, c.err)
		if b.State != c.want || b.Done != 2 || b.Failed+b.Waiting != 1 {
			t.Fatal(b)
		}
	}
}

func TestContinueOnlyFinalGitFailures(t *testing.T) {
	b := GitBatch{State: "failed", Items: []GitItem{{State: "failed", Error: &domain.Diagnostic{Code: "GIT_FAILED"}}}}
	if !canContinueSetup(b, 1) || canContinueSetup(b, 2) {
		t.Fatal("wrong group size")
	}
	b.Cancel = true
	if canContinueSetup(b, 1) {
		t.Fatal("cancelled")
	}
	b.Cancel = false
	b.Items[0].Error.Code = "PLAN_STALE"
	if canContinueSetup(b, 1) {
		t.Fatal("stale")
	}
}
