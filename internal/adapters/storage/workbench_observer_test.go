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
	save("state.json", `{"catalog":{"workspaces":[]},"localState":{"workspaces":[]},"receipts":[]}`)
	state := observe(now.Add(2 * time.Second))
	if state.State == initial.State {
		t.Fatal("the new snapshot was not observed")
	}
	initial.State, initial.Catalog, initial.Placements = state.State, state.Catalog, state.Placements
	if state != initial {
		t.Fatalf("a snapshot changed an unrelated scope: %+v", state)
	}
	save("state.json", `{"catalog":{"workspaces":[]},"localState":{"workspaces":[]},"receipts":[{"planId":"new"}]}`)
	receiptOnly := observe(now.Add(3 * time.Second))
	if receiptOnly.State == state.State || receiptOnly.Catalog != state.Catalog || receiptOnly.Placements != state.Placements {
		t.Fatalf("a receipt changed catalog or placements: %+v", receiptOnly)
	}
	save("state.json", `{"catalog":{"workspaces":[]},"localState":{"workspaces":[{"root":"/new"}]}}`)
	newRoot := observe(now.Add(4 * time.Second))
	if newRoot.Catalog != receiptOnly.Catalog || newRoot.Placements == receiptOnly.Placements {
		t.Fatalf("a root change did not isolate placements: %+v", newRoot)
	}
	save("state.json", `{"catalog":{"workspaces":[{"name":"New"}]},"localState":{"workspaces":[{"root":"/new"}]}}`)
	state = observe(now.Add(5 * time.Second))
	if state.Catalog == newRoot.Catalog || state.Placements != newRoot.Placements {
		t.Fatalf("a catalog change did not isolate its revision: %+v", state)
	}
	journals := filepath.Join(directory, "git-operations")
	if err := os.Mkdir(journals, 0700); err != nil {
		t.Fatal(err)
	}
	const name = "git-operations/op_00000000-0000-4000-8000-000000000001.json"
	save(name, "running")
	active := observe(now.Add(6 * time.Second))
	if active.Git == state.Git {
		t.Fatal("the Git journal was not observed")
	}
	state.Git = active.Git
	if active != state {
		t.Fatalf("a Git journal changed an unrelated scope: %+v", active)
	}
	save(name, "partially-succeeded")
	finished := observe(now.Add(6*time.Second + workbenchDirectoryAudit))
	if finished.Git == active.Git {
		t.Fatal("the periodic audit missed an update to a journal with the same name")
	}
	if err := os.Mkdir(filepath.Join(directory, "git-status"), 0700); err != nil {
		t.Fatal(err)
	}
	save("git-status/repo.json", "cached")
	cached := observe(now.Add(7*time.Second + workbenchDirectoryAudit))
	if cached.GitStatus == finished.GitStatus {
		t.Fatal("the status publication was not observed")
	}
	finished.GitStatus = cached.GitStatus
	if cached != finished {
		t.Fatalf("status publication changed an unrelated scope: %+v", cached)
	}
}
