package application

import (
	"os"
	"runtime"
	"slices"
	"testing"
)

func TestActivationChildEnvironmentPathCase(t *testing.T) {
	a := Activation{Paths: []string{"managed"}}
	prefix := "managed" + string(os.PathListSeparator)
	env := []string{"Path=other"}
	want := []string{"Path=" + prefix + "other"}
	if runtime.GOOS != "windows" {
		env = append(env, "PATH=system")
		want = []string{"Path=other", "PATH=" + prefix + "system"}
		if got := a.ChildEnvironment(env[:1]); !slices.Equal(got, []string{"Path=other", "PATH=managed"}) {
			t.Fatalf("missing PATH: %v", got)
		}
	}
	before := slices.Clone(env)
	if got := a.ChildEnvironment(env); !slices.Equal(got, want) || !slices.Equal(env, before) {
		t.Fatalf("child %v, want %v; parent %v", got, want, env)
	}
}
