package storage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"warigari/internal/domain"
)

func TestRemoveCheckoutPreservesCatalogAndCanRestoreOrCloneAgain(t *testing.T) {
	ctx := context.Background()
	remote := syncRemotes(t)
	s, root := syncDevice(t, remote)
	ws, _, repoID := sourceCatalog(t, s, root, remote)
	checkout := filepath.Join(root, "Work", "project")
	nested := filepath.Join(checkout, ".private", "nested")
	if err := os.MkdirAll(nested, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nested, "notes.txt"), []byte("uncommitted"), 0600); err != nil {
		t.Fatal(err)
	}
	sibling := filepath.Join(root, "Work", "sibling.txt")
	if err := os.WriteFile(sibling, []byte("untouched"), 0600); err != nil {
		t.Fatal(err)
	}
	// Large checkouts must not spend the directory inspection budget on ordinary files.
	for i := range 20001 {
		if err := os.WriteFile(filepath.Join(nested, fmt.Sprintf("file%d", i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	read := func() View {
		t.Helper()
		v, err := s.Load(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	revision := read().Snapshot.CatalogRevision()
	assertBinding := func(want bool) {
		t.Helper()
		v := read()
		if v.Snapshot.CatalogRevision() != revision {
			t.Fatal("checkout operation changed the catalog")
		}
		w, local := v.Snapshot.Find(ws)
		if editRepo(w, repoID) == nil || (binding(local, repoID) != nil) != want {
			t.Fatalf("wanted same catalog entry with binding present=%t", want)
		}
	}
	args := map[string]any{"repositoryId": repoID}
	blocked, err := s.Prepare(ctx, change("repo.remove-checkout", ws, args), false)
	if err != nil || blocked.Plan.State != "blocked" {
		t.Fatalf("removal without risk acknowledgment: %s, %v", blocked.Plan.State, err)
	}
	args["acknowledgeRisk"] = true
	remove := func() domain.Receipt {
		t.Helper()
		receipt, err := s.Execute(ctx, change("repo.remove-checkout", ws, args))
		if err != nil {
			t.Fatal(err)
		}
		assertBinding(false)
		if _, err := os.Lstat(checkout); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("old checkout path still present: %v", err)
		}
		preserved := filepath.Join(root, ".warigari", "trash", receipt.OperationID, repoID)
		if data, err := os.ReadFile(filepath.Join(preserved, ".private", "nested", "notes.txt")); err != nil || string(data) != "uncommitted" {
			t.Fatalf("untracked work was not preserved: %q, %v", data, err)
		}
		if _, err := os.Stat(filepath.Join(preserved, ".git", "HEAD")); err != nil {
			t.Fatal("Git history was not moved with the checkout:", err)
		}
		if data, err := os.ReadFile(sibling); err != nil || string(data) != "untouched" {
			t.Fatalf("sibling file changed: %q, %v", data, err)
		}
		return receipt
	}
	first := remove()
	if _, err = s.Execute(ctx, change("trash.restore", ws, map[string]any{"operationId": first.OperationID, "entityId": repoID})); err != nil {
		t.Fatal(err)
	}
	assertBinding(true)
	last := remove()
	clone, err := s.GitPrepare(ctx, change("repo.clone", ws, map[string]any{"repositoryIds": []string{repoID}}), true)
	if err != nil {
		t.Fatal(err)
	}
	batch, err := s.GitApply(ctx, clone, domain.ID("req"), domain.Hash("clone after removal"))
	if err != nil || batch.State != "succeeded" {
		t.Fatalf("fresh clone: %s, %+v, %v", batch.State, batch.Items, err)
	}
	assertBinding(true)
	if _, err := os.Lstat(nested); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("fresh clone inherited previous local content: %v", err)
	}
	blocked, err = s.Prepare(ctx, change("trash.restore", ws, map[string]any{"operationId": last.OperationID, "entityId": repoID}), false)
	var fault *domain.Fault
	if !errors.As(err, &fault) || fault.Code != "NAME_CONFLICT" || blocked.Plan.State != "blocked" {
		t.Fatalf("restore could overwrite a fresh clone: %s, %v", blocked.Plan.State, err)
	}
}

func TestInterruptedCheckoutRemovalMatchesPhysicalMove(t *testing.T) {
	for _, point := range []string{"before-file-move", "after-file-move"} {
		t.Run(point, func(t *testing.T) {
			ctx := context.Background()
			remote := syncRemotes(t)
			s, root := syncDevice(t, remote)
			ws, _, repoID := sourceCatalog(t, s, root, remote)
			plan, err := s.Prepare(ctx, change("repo.remove-checkout", ws, map[string]any{
				"repositoryId": repoID, "acknowledgeRisk": true,
			}), true)
			if err != nil || plan.Plan.State != "ready" {
				t.Fatalf("plan removal: %s, %v", plan.Plan.State, err)
			}
			s.Fault = func(stage string) error {
				if stage == point {
					return errors.New("simulated interruption")
				}
				return nil
			}
			if _, err = s.Apply(ctx, plan.Plan.ID, domain.ID("req"), domain.Hash(point)); err == nil {
				t.Fatal("interruption missing")
			}
			s.Fault = nil
			if _, err = s.Operate(ctx, plan.File.OperationID, "show"); err != nil {
				t.Fatal(err)
			}
			v, err := s.Load(ctx)
			if err != nil {
				t.Fatal(err)
			}
			w, local := v.Snapshot.Find(ws)
			stillPresent := point == "before-file-move"
			if editRepo(w, repoID) == nil || (binding(local, repoID) != nil) != stillPresent {
				t.Fatalf("binding did not match physical outcome: want present=%t", stillPresent)
			}
			if _, err = s.Operate(ctx, plan.File.OperationID, "resume"); err != nil {
				t.Fatal(err)
			}
			if _, err = os.Lstat(filepath.Join(root, "Work", "project")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("resume did not complete removal: %v", err)
			}
		})
	}
}
