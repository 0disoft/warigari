package storage

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWorkbenchObservationSeparatesSnapshotAndJournalChanges(t *testing.T) {
	directory := t.TempDir()
	observer := &workbenchObserver{}
	now := time.Now()
	observe := func(at time.Time) WorkbenchRevisions {
		t.Helper()
		value, err := observer.observe(t.Context(), directory, at)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	save := func(name string, contents string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(directory, name), []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	initial := observe(now)
	save("unrelated.txt", "private data")
	if got := observe(now.Add(time.Second)); got != initial {
		t.Fatalf("unrelated metadata changed the observation: %+v", got)
	}
	save("state.json", "a snapshot fixture")
	state := observe(now.Add(2 * time.Second))
	if state.State == initial.State {
		t.Fatal("the new snapshot was not observed")
	}
	initial.State = state.State
	if state != initial {
		t.Fatalf("a snapshot changed an unrelated scope: %+v", state)
	}
	journals := filepath.Join(directory, "git-operations")
	if err := os.Mkdir(journals, 0700); err != nil {
		t.Fatal(err)
	}
	const name = "git-operations/op_00000000-0000-4000-8000-000000000001.json"
	save(name, "running")
	active := observe(now.Add(3 * time.Second))
	if active.Git == state.Git {
		t.Fatal("the Git journal was not observed")
	}
	state.Git = active.Git
	if active != state {
		t.Fatalf("a Git journal changed an unrelated scope: %+v", active)
	}
	save(name, "partially-succeeded")
	finished := observe(now.Add(3*time.Second + workbenchDirectoryAudit))
	if finished.Git == active.Git {
		t.Fatal("the periodic audit missed an update to a journal with the same name")
	}
}
