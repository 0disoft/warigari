package storage

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"warigari/internal/adapters/discovery"
	"warigari/internal/domain"
)

func TestUnknownFileJournalAndStaleBackupPreserveCurrentState(t *testing.T) {
	s, root, workspace := registeredFixture(t)
	ctx := context.Background()
	id := addCategory(t, s, workspace, "Old", nil)
	before, err := os.ReadFile(filepath.Join(s.Directory, "state.json"))
	if err != nil {
		t.Fatal(err)
	}
	backupID := filepath.Base(snapshotName(domain.Digest(before)))
	if _, err = s.Execute(ctx, change("category.rename", workspace, map[string]any{"categoryId": id, "name": "New"})); err != nil {
		t.Fatal(err)
	}
	_, err = s.Restore(ctx, backupID, nil, false)
	requireCode(t, err, "PRECONDITION_FAILED")
	journal := filepath.Join(s.Directory, "operations", domain.ID("op")+".json")
	unknown := []byte(`{"format":"warigari.file-operation","schemaVersion":999,"future":true}`)
	if err = os.WriteFile(journal, unknown, 0600); err != nil {
		t.Fatal(err)
	}
	state, _ := os.ReadFile(filepath.Join(s.Directory, "state.json"))
	if _, err = s.Load(ctx); err == nil {
		t.Fatal("unknown journal accepted")
	}
	if _, err = s.Execute(ctx, change("category.rename", workspace, map[string]any{"categoryId": id, "name": "Third"})); err == nil {
		t.Fatal("write ignored unknown journal")
	}
	after, _ := os.ReadFile(filepath.Join(s.Directory, "state.json"))
	preserved, _ := os.ReadFile(journal)
	if !bytes.Equal(state, after) || !bytes.Equal(unknown, preserved) {
		t.Fatal("unknown evidence or current metadata was replaced")
	}
	if _, err = os.Stat(filepath.Join(root, "New")); err != nil {
		t.Fatal("recovery moved a project folder", err)
	}
}

func addCategory(t *testing.T, s *Store, workspace, name string, parent *string) string {
	t.Helper()
	_, err := s.Execute(context.Background(), change("category.add", workspace, map[string]any{"name": name, "parentId": parent}))
	if err != nil {
		t.Fatal(err)
	}
	view, err := s.Load(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	w, _ := view.Snapshot.Find(workspace)
	for _, c := range w.Categories {
		if c.Name == name {
			return c.ID
		}
	}
	t.Fatal("new category missing")
	return ""
}

func TestRootReconciliationRequiresTheOriginalDirectories(t *testing.T) {
	s, root, workspace := registeredFixture(t)
	ctx := context.Background()
	id := addCategory(t, s, workspace, "Projects", nil)
	if err := os.WriteFile(filepath.Join(root, "Projects", "local"), []byte("preserved"), 0600); err != nil {
		t.Fatal(err)
	}
	newRoot := filepath.Join(t.TempDir(), "relocated")
	if err := os.Rename(root, newRoot); err != nil {
		t.Fatal(err)
	}
	canonicalRoot, err := filepath.EvalSymlinks(newRoot)
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Execute(ctx, change("workspace.set-root", workspace, map[string]any{"root": newRoot}))
	requireCode(t, err, "USER_SELECTION_REQUIRED")
	if _, err = s.Execute(ctx, change("workspace.set-root", workspace, map[string]any{"root": newRoot, "reconcileBindings": true})); err != nil {
		t.Fatal(err)
	}
	view, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, local := view.Snapshot.Find(workspace)
	if local.Root != canonicalRoot || binding(local, id).ActualPath != "Projects" {
		t.Fatal("root reconciliation lost the original binding")
	}
	if raw, err := os.ReadFile(filepath.Join(newRoot, "Projects", "local")); err != nil || string(raw) != "preserved" {
		t.Fatal("root reconciliation changed local files", err)
	}
	unrelated := t.TempDir()
	if err = os.Mkdir(filepath.Join(unrelated, "Projects"), 0700); err != nil {
		t.Fatal(err)
	}
	_, err = s.Execute(ctx, change("workspace.set-root", workspace, map[string]any{"root": unrelated, "reconcileBindings": true}))
	requireCode(t, err, "BINDING_AMBIGUOUS")
	view, _ = s.Load(ctx)
	_, local = view.Snapshot.Find(workspace)
	if local.Root != canonicalRoot {
		t.Fatal("unrelated directories replaced verified bindings")
	}
}

func TestCompletedPlanReplayCannotWriteAcrossAnInterruptedOperation(t *testing.T) {
	s, _, workspace := registeredFixture(t)
	ctx := context.Background()
	first, err := s.Prepare(ctx, change("category.add", workspace, map[string]any{"name": "First", "parentId": nil}), true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Apply(ctx, first.Plan.ID, domain.ID("req"), domain.Hash("first")); err != nil {
		t.Fatal(err)
	}
	id := addCategory(t, s, workspace, "Second", nil)
	second, err := s.Prepare(ctx, change("category.rename", workspace, map[string]any{"categoryId": id, "name": "Changed"}), true)
	if err != nil {
		t.Fatal(err)
	}
	s.Fault = func(stage string) error {
		if stage == "before-file-move" {
			return errors.New("simulated interruption")
		}
		return nil
	}
	if _, err = s.Apply(ctx, second.Plan.ID, domain.ID("req"), domain.Hash("second")); err == nil {
		t.Fatal("interruption missing")
	}
	s.Fault = nil
	_, err = s.Apply(ctx, first.Plan.ID, domain.ID("req"), domain.Hash("alias"))
	requireCode(t, err, "STATE_LOCKED")
	if _, err = s.Operate(ctx, second.File.OperationID, "resume"); err != nil {
		t.Fatal("replay must not invalidate operation recovery", err)
	}
}

func TestDestinationRaceStopsWithoutClobberAndCanBeReplanned(t *testing.T) {
	s, root, workspace := registeredFixture(t)
	ctx := context.Background()
	id := addCategory(t, s, workspace, "Old", nil)
	plan, err := s.Prepare(ctx, change("category.rename", workspace, map[string]any{"categoryId": id, "name": "New"}), true)
	if err != nil {
		t.Fatal(err)
	}
	s.Fault = func(stage string) error {
		if stage == "before-file-move" {
			_ = os.Mkdir(filepath.Join(root, "New"), 0700)
			_ = os.WriteFile(filepath.Join(root, "New", "preserve"), []byte("occupied"), 0600)
		}
		return nil
	}
	_, err = s.Apply(ctx, plan.Plan.ID, domain.ID("req"), domain.Hash("race"))
	if err == nil {
		t.Fatal("destination race not blocked")
	}
	s.Fault = nil
	view, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, local := view.Snapshot.Find(workspace)
	if binding(local, id).ActualPath != "Old" {
		t.Fatal("failed rename invented a new actual path")
	}
	if _, err = s.Operate(ctx, plan.File.OperationID, "cancel"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Execute(ctx, change("category.rename", workspace, map[string]any{"categoryId": id, "name": "Alternative"})); err != nil {
		t.Fatal(err)
	}
	raw, _ := os.ReadFile(filepath.Join(root, "New", "preserve"))
	if string(raw) != "occupied" {
		t.Fatal("race destination was overwritten")
	}
}
func TestSymlinkParentSwapAndGitLocksBlockFileWork(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink privileges are not assumed")
	}
	s, root, workspace := registeredFixture(t)
	ctx := context.Background()
	id := addCategory(t, s, workspace, "Old", nil)
	parent := addCategory(t, s, workspace, "Parent", nil)
	outside := t.TempDir()
	plan, err := s.Prepare(ctx, change("category.move", workspace, map[string]any{"categoryId": id, "parentId": parent}), true)
	if err != nil {
		t.Fatal(err)
	}
	s.Fault = func(stage string) error {
		if stage == "before-file-move" {
			_ = os.Rename(filepath.Join(root, "Parent"), filepath.Join(root, "Parent-original"))
			_ = os.Symlink(outside, filepath.Join(root, "Parent"))
		}
		return nil
	}
	_, err = s.Apply(ctx, plan.Plan.ID, domain.ID("req"), domain.Hash("link"))
	if err == nil {
		t.Fatal("linked parent accepted")
	}
	s.Fault = nil
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatal("file work escaped its root")
	}
	if _, err = os.Stat(filepath.Join(root, "Old")); err != nil {
		t.Fatal("source was moved through a swapped parent")
	}
	other, otherRoot, otherWorkspace := registeredFixture(t)
	repo := filepath.Join(otherRoot, "repo")
	initRepository(t, repo)
	report, err := other.Scan(ctx, otherWorkspace, discovery.Options{})
	if err != nil {
		t.Fatal(err)
	}
	candidate := selected(t, report, "repo")
	if _, err = other.Execute(ctx, change("scan.register", otherWorkspace, map[string]any{"scanId": report.ID, "candidateIds": []string{candidate.ID}})); err != nil {
		t.Fatal(err)
	}
	_ = os.WriteFile(filepath.Join(repo, ".git", "index.lock"), []byte("lock"), 0600)
	blocked, err := other.Prepare(ctx, change("repo.rename", otherWorkspace, map[string]any{"repositoryId": candidate.EntityID, "directoryName": "Changed"}), true)
	if err != nil {
		t.Fatal(err)
	}
	if blocked.Plan.State != "blocked" {
		t.Fatal("Git lock did not block relocation")
	}
}
func TestKeepFilesConflictChoicesAndWorkspaceRootPreservation(t *testing.T) {
	s, root, workspace := registeredFixture(t)
	ctx := context.Background()
	id := addCategory(t, s, workspace, "Keep", nil)
	_ = os.WriteFile(filepath.Join(root, "Keep", "personal"), []byte("keep"), 0600)
	if _, err := s.Execute(ctx, change("category.remove", workspace, map[string]any{"categoryId": id, "removalPolicy": "keep-files"})); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "Keep", "personal")); err != nil {
		t.Fatal("catalog-only removal changed files")
	}
	blocked, err := s.Prepare(ctx, change("category.add", workspace, map[string]any{"name": "Keep", "parentId": nil}), true)
	if err != nil {
		t.Fatal(err)
	}
	conflict := blocked.Plan.Conflicts[0].(map[string]any)
	resolved, err := s.Resolve(ctx, blocked.Plan.ID, domain.ID("req"), domain.Hash("adopt"), []map[string]any{{"conflictId": conflict["id"], "choice": "bind-existing"}}, true)
	if err != nil {
		t.Fatal(err)
	}
	if resolved.Plan.State != "ready" {
		t.Fatal("explicit directory adoption remained blocked")
	}
	if _, err = s.Apply(ctx, resolved.Plan.ID, domain.ID("req"), domain.Hash("adopt apply")); err != nil {
		t.Fatal(err)
	}
	if _, err = s.Execute(ctx, change("workspace.remove", workspace, map[string]any{"removalPolicy": "quarantine"})); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(root); err != nil || !info.IsDir() {
		t.Fatal("workspace root was removed")
	}
	trash, err := s.Trash(ctx, workspace)
	if err != nil || len(trash) != 1 {
		t.Fatal("missing workspace subtree receipt", err)
	}
	if _, err = s.Execute(ctx, change("trash.restore", workspace, map[string]any{"operationId": trash[0]["operationId"], "entityId": trash[0]["entityId"]})); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(filepath.Join(root, "Keep", "personal")); err != nil || string(raw) != "keep" {
		t.Fatal("workspace-subtree restore lost data", err)
	}
}

func TestStoppedCaseRenameCanBeReplannedFromOwnedStaging(t *testing.T) {
	s, root, workspace := registeredFixture(t)
	ctx := context.Background()
	id := addCategory(t, s, workspace, "Case", nil)
	_ = os.WriteFile(filepath.Join(root, "Case", "keep"), []byte("keep"), 0600)
	plan, err := s.Prepare(ctx, change("category.rename", workspace, map[string]any{"categoryId": id, "name": "case"}), true)
	if err != nil {
		t.Fatal(err)
	}
	s.Fault = func(stage string) error {
		if stage == "after-file-checkpoint" {
			return errors.New("stop after staging")
		}
		return nil
	}
	_, err = s.Apply(ctx, plan.Plan.ID, domain.ID("req"), domain.Hash("staging"))
	if err == nil {
		t.Fatal("interruption missing")
	}
	s.Fault = nil
	if _, err = s.Operate(ctx, plan.File.OperationID, "cancel"); err != nil {
		t.Fatal(err)
	}
	pending, err := s.Catalog(ctx, workspace)
	if err != nil {
		t.Fatal(err)
	}
	rows := pending["categories"].([]any)
	if !rows[0].(map[string]any)["unapplied"].(bool) {
		t.Fatal("staged folder was reported fully applied")
	}
	if _, err = s.Execute(ctx, change("category.edit", workspace, map[string]any{"categoryId": id, "name": "Recovered", "parentId": nil})); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(filepath.Join(root, "Recovered", "keep")); err != nil || string(raw) != "keep" {
		t.Fatal("owned staging recovery lost content", err)
	}
}
func TestCategoryFilePlansPreserveContentAndBlockOccupiedDestinations(t *testing.T) {
	s, root, workspace := registeredFixture(t)
	ctx := context.Background()
	id := addCategory(t, s, workspace, "Old", nil)
	marker := filepath.Join(root, "Old", "uncommitted.txt")
	_ = os.WriteFile(marker, []byte("preserve these bytes"), 0600)
	c := change("category.rename", workspace, map[string]any{"categoryId": id, "name": "New"})
	plan, err := s.Prepare(ctx, c, true)
	if err != nil {
		t.Fatal(err)
	}
	if plan.Plan.State != "ready" {
		t.Fatalf("blocked: %+v", plan.Plan.Conflicts)
	}
	if _, err = os.Stat(filepath.Join(root, "Old")); err != nil {
		t.Fatal("preview moved source")
	}
	if _, err = s.Apply(ctx, plan.Plan.ID, domain.ID("req"), domain.Hash(plan.Plan.ID)); err != nil {
		t.Fatal(err)
	}
	content, err := os.ReadFile(filepath.Join(root, "New", "uncommitted.txt"))
	if err != nil || string(content) != "preserve these bytes" {
		t.Fatal("content was lost", err)
	}
	_ = os.Mkdir(filepath.Join(root, "Occupied"), 0700)
	_ = os.WriteFile(filepath.Join(root, "Occupied", "keep.txt"), []byte("occupied"), 0600)
	blocked, err := s.Prepare(ctx, change("category.rename", workspace, map[string]any{"categoryId": id, "name": "Occupied"}), true)
	if err != nil {
		t.Fatal(err)
	}
	if blocked.Plan.State != "blocked" {
		t.Fatal("occupied destination was not blocked")
	}
	_, err = s.Apply(ctx, blocked.Plan.ID, domain.ID("req"), domain.Hash("blocked"))
	requireCode(t, err, "PLAN_BLOCKED")
	content, _ = os.ReadFile(filepath.Join(root, "Occupied", "keep.txt"))
	if string(content) != "occupied" {
		t.Fatal("occupied destination changed")
	}
	casePlan, err := s.Prepare(ctx, change("category.rename", workspace, map[string]any{"categoryId": id, "name": "new"}), true)
	if err != nil {
		t.Fatal(err)
	}
	if len(casePlan.File.Steps) != 2 {
		t.Fatal("case-only rename did not stage")
	}
	if _, err = s.Apply(ctx, casePlan.Plan.ID, domain.ID("req"), domain.Hash("case")); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(root, "new", "uncommitted.txt")); err != nil {
		t.Fatal(err)
	}
}

func TestSubtreeMovesQuarantineAndRestore(t *testing.T) {
	s, root, workspace := registeredFixture(t)
	ctx := context.Background()
	repo := filepath.Join(root, "Group", "project")
	initRepository(t, repo)
	marker := filepath.Join(repo, "local.txt")
	_ = os.WriteFile(marker, []byte("local work"), 0600)
	report, err := s.Scan(ctx, workspace, discovery.Options{})
	if err != nil {
		t.Fatal(err)
	}
	candidate := selected(t, report, "Group/project")
	if _, err = s.Execute(ctx, change("scan.register", workspace, map[string]any{"scanId": report.ID, "candidateIds": []string{candidate.ID}})); err != nil {
		t.Fatal(err)
	}
	view, _ := s.Load(ctx)
	w, _ := view.Snapshot.Find(workspace)
	group := w.Categories[0].ID
	parent := addCategory(t, s, workspace, "Company", nil)
	if _, err = s.Execute(ctx, change("category.move", workspace, map[string]any{"categoryId": group, "parentId": parent})); err != nil {
		t.Fatal(err)
	}
	moved := filepath.Join(root, "Company", "Group", "project", "local.txt")
	if raw, err := os.ReadFile(moved); err != nil || string(raw) != "local work" {
		t.Fatal("subtree lost local content", err)
	}
	_, err = s.Prepare(ctx, change("category.move", workspace, map[string]any{"categoryId": parent, "parentId": group}), true)
	if err == nil {
		t.Fatal("category cycle accepted")
	}
	blocked, err := s.Prepare(ctx, change("category.remove", workspace, map[string]any{"categoryId": group, "removalPolicy": "quarantine"}), true)
	if err != nil {
		t.Fatal(err)
	}
	if blocked.Plan.State != "blocked" {
		t.Fatal("unknown Git risk not acknowledged")
	}
	receipt, err := s.Execute(ctx, change("category.remove", workspace, map[string]any{"categoryId": group, "removalPolicy": "quarantine", "acknowledgeRisk": true}))
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(moved); !os.IsNotExist(err) {
		t.Fatal("source not quarantined")
	}
	trash, err := s.Trash(ctx, workspace)
	if err != nil || len(trash) != 1 {
		t.Fatal("missing receipt", err)
	}
	if _, err = s.Execute(ctx, change("trash.restore", workspace, map[string]any{"operationId": receipt.OperationID, "entityId": group})); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(moved); err != nil || string(raw) != "local work" {
		t.Fatal("restore lost local content", err)
	}
	trash, err = s.Trash(ctx, workspace)
	if err != nil || trash[0]["state"] != "restored" {
		t.Fatal("restore receipt not updated", err)
	}
}

func TestInterruptedMoveReconcilesActualBindingsAndResumesOnce(t *testing.T) {
	for _, point := range []string{"file-intent", "before-file-move", "after-file-move", "after-file-checkpoint"} {
		t.Run(point, func(t *testing.T) {
			s, root, workspace := registeredFixture(t)
			ctx := context.Background()
			id := addCategory(t, s, workspace, "Old", nil)
			_ = os.WriteFile(filepath.Join(root, "Old", "keep"), []byte("keep"), 0600)
			plan, err := s.Prepare(ctx, change("category.rename", workspace, map[string]any{"categoryId": id, "name": "New"}), true)
			if err != nil {
				t.Fatal(err)
			}
			s.Fault = func(stage string) error {
				if stage == point {
					return errors.New("simulated interruption")
				}
				return nil
			}
			_, err = s.Apply(ctx, plan.Plan.ID, domain.ID("req"), domain.Hash(point))
			if err == nil {
				t.Fatal("interruption missing")
			}
			s.Fault = nil
			view, err := s.Load(ctx)
			if err != nil {
				t.Fatal(err)
			}
			_, local := view.Snapshot.Find(workspace)
			actual := binding(local, id).ActualPath
			if _, err = os.Stat(filepath.Join(root, actual)); err != nil {
				t.Fatal("binding does not describe the physical location", actual, err)
			}
			if _, err = s.Operate(ctx, plan.File.OperationID, "resume"); err != nil {
				t.Fatal(err)
			}
			if _, err = s.Apply(ctx, plan.Plan.ID, domain.ID("req"), domain.Hash("replay")); err != nil {
				t.Fatal(err)
			}
			if raw, err := os.ReadFile(filepath.Join(root, "New", "keep")); err != nil || string(raw) != "keep" {
				t.Fatal("recovery lost content", err)
			}
		})
	}
}
