package storage

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
	"warigari/internal/domain"
)

const fileMoveWorkerExitCode = 71

func TestFileMoveRecoveryAfterWorkerExit(t *testing.T) {
	s, root, workspace := registeredFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	category := addCategory(t, s, workspace, "Old", nil)
	const contents = "local work to preserve"
	if err := os.WriteFile(filepath.Join(root, "Old", "note.txt"), []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	plan, err := s.Prepare(ctx, change("category.rename", workspace, map[string]any{"categoryId": category, "name": "New"}), true)
	if err != nil {
		t.Fatal(err)
	}
	requestID, digest := domain.ID("req"), domain.Hash("file move worker exit")
	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	worker := exec.CommandContext(ctx, binary, "-test.run=^TestFileMoveExitWorker$")
	worker.Env = append(os.Environ(), "WARIGARI_TEST_FILE_MOVE_DATA="+s.Directory,
		"WARIGARI_TEST_FILE_MOVE_PLAN="+plan.Plan.ID, "WARIGARI_TEST_FILE_MOVE_REQUEST="+requestID,
		"WARIGARI_TEST_FILE_MOVE_DIGEST="+digest)
	output, err := worker.CombinedOutput()
	var exited *exec.ExitError
	if !errors.As(err, &exited) || exited.ExitCode() != fileMoveWorkerExitCode {
		t.Fatalf("worker did not exit immediately after the move: %v\n%s", err, output)
	}

	operationID := plan.File.OperationID
	journal := filepath.Join(s.Directory, "operations", operationID+".json")
	raw, err := os.ReadFile(journal)
	if err != nil {
		t.Fatal(err)
	}
	var pending FileOperation
	if err := json.Unmarshal(raw, &pending); err != nil {
		t.Fatal(err)
	}
	if pending.Operation.State != "running" || pending.Operation.Finished != nil || pending.Pending != 0 || len(pending.Steps) != 1 || pending.Steps[0].Done {
		t.Fatalf("worker exit did not leave the rename awaiting its checkpoint: %s", raw)
	}
	if _, err := os.Stat(filepath.Join(root, "Old")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("source should already have moved: %v", err)
	}
	destination := filepath.Join(root, "New", "note.txt")
	if raw, err := os.ReadFile(destination); err != nil || string(raw) != contents {
		t.Fatalf("the on-disk move was incomplete: %q, %v", raw, err)
	}

	reopened, err := New(s.Directory, s.Validator)
	if err != nil {
		t.Fatal(err)
	}
	history, err := reopened.Operate(ctx, operationID, "show")
	if err != nil {
		t.Fatal(err)
	}
	if history["operation"].(Operation).State != "interrupted" || history["completedSteps"] != 1 {
		t.Fatalf("recovery did not infer the completed rename: %+v", history)
	}
	reopened.Fault = func(point string) error {
		if point == "before-file-move" {
			return errors.New("recovery tried to repeat the rename")
		}
		return nil
	}
	resumed, err := reopened.Operate(ctx, operationID, "resume")
	if err != nil {
		t.Fatal(err)
	}
	if resumed["operation"].(Operation).State != "succeeded" || resumed["completedSteps"] != 1 {
		t.Fatalf("resume did not finish the recovered operation: %+v", resumed)
	}
	receipt, err := reopened.Apply(ctx, plan.Plan.ID, requestID, digest)
	if err != nil || receipt.OperationID != operationID || receipt.RequestID != requestID {
		t.Fatalf("replaying the request did not return the original receipt: %+v, %v", receipt, err)
	}
	view, err := reopened.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, local := view.Snapshot.Find(workspace)
	if actual := binding(local, category).ActualPath; actual != "New" {
		t.Fatalf("the recovered binding points to %q", actual)
	}
	count := 0
	if err := reopened.locked(ctx, false, func(root *os.Root) error {
		return reopened.visitReceiptEntries(root, view.Snapshot, make(map[string]bool), func(key string, saved domain.Receipt) {
			if key == saved.RequestID && saved.PlanID == plan.Plan.ID {
				count++
			}
		})
	}); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("recovery and replay left %d receipts for one plan", count)
	}
	if raw, err := os.ReadFile(destination); err != nil || string(raw) != contents {
		t.Fatalf("recovery did not preserve the moved file: %q, %v", raw, err)
	}
}

func TestFileMoveExitWorker(t *testing.T) {
	directory := os.Getenv("WARIGARI_TEST_FILE_MOVE_DATA")
	if directory == "" {
		return
	}
	validator, err := domain.DefaultValidator()
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(directory, validator)
	if err != nil {
		t.Fatal(err)
	}
	s.Fault = func(point string) error {
		if point == "after-file-move" {
			os.Exit(fileMoveWorkerExitCode)
		}
		return nil
	}
	_, err = s.Apply(context.Background(), os.Getenv("WARIGARI_TEST_FILE_MOVE_PLAN"),
		os.Getenv("WARIGARI_TEST_FILE_MOVE_REQUEST"), os.Getenv("WARIGARI_TEST_FILE_MOVE_DIGEST"))
	t.Fatalf("rename did not reach the worker exit checkpoint: %v", err)
}
