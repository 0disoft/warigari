package storage

import (
	"errors"
	"testing"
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
