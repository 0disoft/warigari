package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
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

func TestStoppedCaseRenameRequiresFreshPlan(t *testing.T) {
	for _, test := range []struct {
		point     string
		completed int
	}{{"file-intent", 0}, {"after-file-checkpoint", 1}} {
		t.Run(test.point, func(t *testing.T) {
			s, root, workspace := registeredFixture(t)
			ctx := context.Background()
			id := addCategory(t, s, workspace, "Case", nil)
			if err := os.WriteFile(filepath.Join(root, "Case", "keep"), []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
			plan, err := s.Prepare(ctx, change("category.rename", workspace, map[string]any{"categoryId": id, "name": "case"}), true)
			if err != nil {
				t.Fatal(err)
			}
			s.Fault = func(stage string) error {
				if stage == test.point {
					return errors.New("simulated interruption")
				}
				return nil
			}
			request, digest := domain.ID("req"), domain.Hash(test.point)
			if _, err = s.Apply(ctx, plan.Plan.ID, request, digest); err == nil {
				t.Fatal("interruption missing")
			}
			s.Fault = nil
			opID := plan.File.OperationID
			stopped, err := s.Operate(ctx, opID, "cancel")
			if err != nil || stopped["completedSteps"] != test.completed || stopped["operation"].(Operation).State != "cancelled" {
				t.Fatal("stop did not preserve completed steps", stopped, err)
			}
			before, err := s.Load(ctx)
			if err != nil {
				t.Fatal(err)
			}
			resumed, err := s.Operate(ctx, opID, "resume")
			if err == nil {
				t.Fatalf("cancelled operation advanced from %v to %v completed moves", stopped["completedSteps"], resumed["completedSteps"])
			}
			requireCode(t, err, "PLAN_BLOCKED")
			var rejection *OperationError
			if !errors.As(err, &rejection) || rejection.OperationID != opID || rejection.Partial {
				t.Fatalf("resume must report the operation ID without claiming new partial work: %+v", rejection)
			}
			_, err = s.Apply(ctx, plan.Plan.ID, request, digest)
			requireCode(t, err, "PLAN_BLOCKED")
			again, err := s.Operate(ctx, opID, "cancel")
			if err != nil || domain.Hash(again) != domain.Hash(stopped) {
				t.Fatal("repeated stop changed the terminal journal", err)
			}
			after, err := s.Load(ctx)
			if err != nil || *after.Digest != *before.Digest {
				t.Fatal("replay changed the snapshot", err)
			}
			_, local := after.Snapshot.Find(workspace)
			actual := binding(local, id).ActualPath
			wantPath := "Case"
			if test.completed == 1 {
				wantPath = plan.File.Steps[0].To
				catalog, err := s.Catalog(ctx, workspace)
				if err != nil {
					t.Fatal(err)
				}
				if !catalog["categories"].([]any)[0].(map[string]any)["unapplied"].(bool) {
					t.Fatal("staged folder was reported fully applied")
				}
			}
			if actual != wantPath {
				t.Fatalf("cancelled rename moved from %q to %q", wantPath, actual)
			}
			if raw, err := os.ReadFile(filepath.Join(root, actual, "keep")); err != nil || string(raw) != "keep" {
				t.Fatal("cancelled rename did not preserve the bound folder", err)
			}
			if _, err = s.Execute(ctx, change("category.edit", workspace, map[string]any{"categoryId": id, "name": "Recovered", "parentId": nil})); err != nil {
				t.Fatal(err)
			}
			if raw, err := os.ReadFile(filepath.Join(root, "Recovered", "keep")); err != nil || string(raw) != "keep" {
				t.Fatal("fresh plan lost content", err)
			}
		})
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

func TestQuarantineIncludesDetachedBindingsWithSimilarPaths(t *testing.T) {
	s, root, workspace := registeredFixture(t)
	ctx := context.Background()
	group := addCategory(t, s, workspace, "Group", nil)
	child := addCategory(t, s, workspace, "Child", &group)
	view, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(filepath.Join(root, "Group", "Child"), filepath.Join(root, "Group-extra")); err != nil {
		t.Fatal(err)
	}
	_, local := view.Snapshot.Find(workspace)
	detached := binding(local, child)
	detached.ActualPath = "Group-extra"
	detached.AppliedRevision = nil
	view.Snapshot.Refresh()

	req := change("category.remove", workspace, map[string]any{"categoryId": group, "removalPolicy": "quarantine"})
	plan, err := s.prepareFiles(ctx, nil, view, req, false, nil)
	if err != nil || plan.Plan.State != "ready" {
		t.Fatalf("quarantine preview: %s, %v", plan.Plan.State, err)
	}
	steps := plan.File.Steps
	if len(steps) != 2 || steps[0].EntityID != group || steps[0].From != "Group" ||
		steps[1].EntityID != child || steps[1].From != "Group-extra" {
		t.Fatalf("wrong quarantine roots: %+v", steps)
	}
	evidence := domain.Hash(plan.File)
	if plan.RootEvidence != evidence || len(plan.Plan.Preconditions) != len(steps) {
		t.Fatalf("unexpected quarantine plan evidence or precondition count: %+v", plan.Plan.Preconditions)
	}
	for _, precondition := range plan.Plan.Preconditions {
		guard := precondition.(map[string]any)
		if guard["kind"] != "source-identity" || guard["evidence"] != evidence {
			t.Fatalf("wrong quarantine precondition: %+v", guard)
		}
	}
}

func TestDetachedQuarantineReceiptsRestoreInEitherOrder(t *testing.T) {
	for _, orderName := range []string{"parent first", "child first", "legacy parent first"} {
		t.Run(orderName, func(t *testing.T) {
			ctx := context.Background()
			s, root, workspace := registeredFixture(t)
			group := addCategory(t, s, workspace, "Group", nil)
			child := addCategory(t, s, workspace, "Child", &group)
			nested := addCategory(t, s, workspace, "Nested", &child)
			if err := os.Rename(filepath.Join(root, "Group", "Child"), filepath.Join(root, "Group-extra")); err != nil {
				t.Fatal(err)
			}
			if err := s.locked(ctx, true, func(store *os.Root) error {
				view, err := s.load(store, true)
				if err != nil {
					return err
				}
				_, local := view.Snapshot.Find(workspace)
				for id, actual := range map[string]string{child: "Group-extra", nested: "Group-extra/Nested"} {
					b := binding(local, id)
					b.ActualPath, b.AppliedRevision = actual, nil
				}
				return s.commit(store, view, view.Snapshot)
			}); err != nil {
				t.Fatal(err)
			}
			receipt, err := s.Execute(ctx, change("category.remove", workspace, map[string]any{
				"categoryId": group, "removalPolicy": "quarantine",
			}))
			if err != nil {
				t.Fatal(err)
			}
			order := []string{group, child}
			if orderName == "child first" {
				order = []string{child, group}
			}
			for _, id := range order {
				restored, err := s.Execute(ctx, change("trash.restore", workspace, map[string]any{
					"operationId": receipt.OperationID, "entityId": id,
				}))
				if err != nil {
					t.Fatal(err)
				}
				if orderName == "legacy parent first" && id == group {
					if err := s.locked(ctx, true, func(store *os.Root) error {
						view, err := s.load(store, true)
						if err != nil {
							return err
						}
						// Simulate a previous build which published the detached
						// child and its descendant without their local bindings.
						ops, err := s.operations(store)
						if err != nil {
							return err
						}
						target := domain.Clone(view.Snapshot)
						w, _ := target.Find(workspace)
						for _, op := range ops {
							if op.Operation.ID == receipt.OperationID {
								original, _ := op.Base.Find(workspace)
								w.Categories = append(w.Categories, *editCategory(original, child), *editCategory(original, nested))
							}
						}
						target.Refresh()
						for _, op := range ops {
							if op.Operation.ID == restored.OperationID {
								op.Plan.Draft = domain.Clone(target)
								op.Plan.Draft.Receipts = []domain.Receipt{}
								op.Plan.Plan.TargetCatalogRevision = target.CatalogRevision()
								op.Plan.Plan.TargetLocalRevision = target.Local.Revision
								for _, action := range op.Plan.Plan.Actions {
									switch action["kind"] {
									case "catalog-write":
										action["targetRevision"] = op.Plan.Plan.TargetCatalogRevision
									case "local-state-write":
										action["targetStateRevision"] = op.Plan.Plan.TargetLocalRevision
									}
								}
								if err := s.saveOperation(store, op); err != nil {
									return err
								}
							}
						}
						return s.commit(store, view, target)
					}); err != nil {
						t.Fatal(err)
					}
				}
			}
			view, err := s.Load(ctx)
			if err != nil {
				t.Fatal(err)
			}
			w, local := view.Snapshot.Find(workspace)
			paths := domain.WorkspacePaths(*w)
			for id, want := range map[string]string{group: "Group", child: "Group-extra", nested: "Group-extra/Nested"} {
				b := binding(local, id)
				if paths[id] != want || b == nil || b.ActualPath != want || b.Orphaned || b.AppliedRevision == nil {
					t.Fatalf("wanted verified placement at %s, got %s and %+v", want, paths[id], b)
				}
				if info, err := os.Stat(filepath.Join(root, want)); err != nil || !info.IsDir() {
					t.Fatalf("missing restored directory %s: %v", want, err)
				}
			}
		})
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
	if err != nil || len(trash) != 1 || trash[0]["state"] != "restored" {
		t.Fatal("restore receipt not updated", err)
	}
	history, err := s.Operate(ctx, "", "list")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range history["operations"].([]any) {
		row := entry.(map[string]any)
		if row["operation"].(Operation).ID == receipt.OperationID {
			if domain.Hash(row["quarantine"]) != domain.Hash(trash) {
				t.Fatal("history did not show the restored receipt")
			}
			return
		}
	}
	t.Fatal("history did not show the quarantine operation")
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
			history, err := s.Operate(ctx, plan.File.OperationID, "show")
			if err != nil {
				t.Fatal(err)
			}
			wantCompleted := 0
			if point == "after-file-move" || point == "after-file-checkpoint" {
				wantCompleted = 1
			}
			if history["completedSteps"] != wantCompleted || history["operation"].(Operation).State != "interrupted" {
				t.Fatalf("history missed the recovered checkpoint: state=%s completedSteps=%v",
					history["operation"].(Operation).State, history["completedSteps"])
			}
			journal := filepath.Join(s.Directory, "operations", plan.File.OperationID+".json")
			info, err := os.Stat(journal)
			if err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(journal)
			if err != nil {
				t.Fatal(err)
			}
			var interrupted FileOperation
			if err = json.Unmarshal(before, &interrupted); err != nil || interrupted.Pending != -1 || interrupted.Operation.Finished == nil {
				t.Fatalf("first inspection did not record the interruption and resolve the pending step: %v", err)
			}
			view, err := s.Load(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = s.Operate(ctx, "", "list"); err != nil {
				t.Fatal(err)
			}
			after, err := os.ReadFile(journal)
			if err != nil || !bytes.Equal(before, after) {
				t.Fatalf("inspection changed the interrupted journal: %v", err)
			}
			current, err := os.Stat(journal)
			if err != nil || !os.SameFile(info, current) {
				t.Fatalf("inspection replaced the interrupted journal: %v", err)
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

func TestFileFailureReportsJournalWriteFailure(t *testing.T) {
	for _, mode := range []string{"interrupted", "failed"} {
		t.Run(mode, func(t *testing.T) {
			s, root, workspace := registeredFixture(t)
			id := addCategory(t, s, workspace, "Old", nil)
			plan, err := s.Prepare(t.Context(), change("category.rename", workspace, map[string]any{"categoryId": id, "name": "New"}), true)
			if err != nil {
				t.Fatal(err)
			}
			journal := filepath.Join(s.Directory, "operations", plan.File.OperationID+".json")
			s.Fault = func(stage string) error {
				if stage != "before-file-move" {
					return nil
				}
				if err := os.Rename(journal, journal+".saved"); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(journal, 0700); err != nil {
					t.Fatal(err)
				}
				if mode == "interrupted" {
					return domain.Fail("CANCELLED", "Stopped by fixture.")
				}
				if err := os.Mkdir(filepath.Join(root, "New"), 0700); err != nil {
					t.Fatal(err)
				}
				return nil
			}
			_, err = s.Apply(t.Context(), plan.Plan.ID, domain.ID("req"), domain.Hash(mode))
			var op *OperationError
			if !errors.As(err, &op) || op.OperationID != plan.File.OperationID || !strings.Contains(op.Error(), "journal") || !strings.Contains(op.Error(), "IO_FAILED") {
				t.Fatalf("missing operation or journal failure: %v", err)
			}
			if mode == "interrupted" && (op.Fault.Code != "CANCELLED" || !strings.Contains(op.Error(), "Stopped by fixture.")) {
				t.Fatalf("lost original cause: %+v", op.Fault)
			}
			if _, err := os.Stat(filepath.Join(root, "Old")); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestReceiptPurge(t *testing.T) {
	for _, scenario := range []string{"complete", "link", "parent", "permission", "changed", "missing", "before-file-purge", "after-file-purge", "purge-authorized", "workspace"} {
		t.Run(scenario, func(t *testing.T) {
			s, root, w := registeredFixture(t)
			ctx := context.Background()
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			id := addCategory(t, s, w, "Saved", nil)
			other := addCategory(t, s, w, "Other", nil)
			original := filepath.Join(root, "Saved")
			must(os.WriteFile(filepath.Join(original, "item"), []byte("old"), 0600))
			q := func(id string) string {
				receipt, err := s.Execute(ctx, change("category.remove", w, map[string]any{"categoryId": id, "removalPolicy": "quarantine"}))
				must(err)
				return receipt.OperationID
			}
			otherPath := filepath.Join(root, quarantinePath(q(other), other))
			var op string
			if scenario == "workspace" {
				receipt, err := s.Execute(ctx, change("workspace.remove", w, map[string]any{"removalPolicy": "quarantine"}))
				must(err)
				op = receipt.OperationID
			} else {
				op = q(id)
			}
			saved := filepath.Join(root, quarantinePath(op, id))
			item := filepath.Join(saved, "item")
			must(os.Mkdir(original, 0700))
			must(os.WriteFile(filepath.Join(original, "item"), []byte("new"), 0600))
			before, err := s.Load(ctx)
			must(err)
			status := func(want string) {
				t.Helper()
				rows, err := s.InspectTrash(ctx, w)
				must(err)
				for _, r := range rows {
					if r["operationId"] == op && r["status"] == want {
						return
					}
				}
				t.Fatalf("want %s, got %v", want, rows)
			}
			status("recoverable")
			req := change("trash.purge", w, map[string]any{"operationId": op, "entityId": id, "acknowledgeRisk": true})
			plan, err := s.Prepare(ctx, req, true)
			must(err)
			apply := func() error { _, err := s.Apply(ctx, plan.Plan.ID, domain.ID("req"), domain.Hash("purge")); return err }
			switch scenario {
			case "link":
				if err := os.Symlink(original, filepath.Join(saved, "link")); err != nil {
					t.Skip(err)
				}
			case "parent":
				p := filepath.Dir(saved)
				must(os.Rename(p, p+"-old"))
				must(os.Mkdir(p, 0700))
				must(os.Rename(filepath.Join(p+"-old", id), saved))
				status("unknown")
			case "permission":
				if runtime.GOOS == "windows" {
					t.Skip("POSIX permissions")
				}
				must(os.Chmod(filepath.Dir(saved), 0))
				defer os.Chmod(filepath.Dir(saved), 0700)
				if _, err := os.Stat(item); err == nil {
					t.Skip("privileged user")
				}
				status("unknown")
			case "changed":
				must(os.WriteFile(item, []byte("bad"), 0600))
			case "missing":
				must(os.Rename(saved, saved+"-moved"))
				status("missing")
			case "before-file-purge", "after-file-purge", "purge-authorized":
				s.Fault = func(point string) error {
					if point == scenario {
						return errors.New("interrupt")
					}
					return nil
				}
				if apply() == nil {
					t.Fatal("expected interruption")
				}
				s.Fault = nil
				if scenario == "purge-authorized" {
					staged := filepath.Join(root, plan.File.Steps[1].From)
					must(os.Remove(filepath.Join(staged, "item")))
					extra := filepath.Join(staged, "unexpected")
					must(os.WriteFile(extra, []byte("keep"), 0600))
					if _, err = s.Operate(ctx, plan.File.OperationID, "resume"); err == nil {
						t.Fatal("deleted an unreviewed file")
					}
					must(os.Remove(extra))
				}
				_, err = s.Operate(ctx, plan.File.OperationID, "resume")
				must(err)
			case "complete", "workspace":
				must(apply())
				must(apply())
			}
			switch scenario {
			case "complete", "workspace", "before-file-purge", "after-file-purge", "purge-authorized":
				status("purged")
				if _, err := os.Stat(saved); !os.IsNotExist(err) {
					t.Fatal("copy remains")
				}
				req.RequestID = domain.ID("req")
				if _, err := s.Prepare(ctx, req, false); err == nil {
					t.Fatal("purged twice")
				}
				rows, err := s.Trash(ctx, w)
				must(err)
				if len(rows) != 1 || rows[0]["entityId"] != other {
					t.Fatal(rows)
				}
			default:
				if apply() == nil {
					t.Fatal("unsafe plan applied")
				}
			}
			_, err = os.Stat(otherPath)
			must(err)
			b, err := os.ReadFile(filepath.Join(original, "item"))
			must(err)
			if string(b) != "new" {
				t.Fatal("original path changed")
			}
			after, err := s.Load(ctx)
			must(err)
			if before.Snapshot.CatalogRevision() != after.Snapshot.CatalogRevision() || domain.Hash(before.Snapshot.Local) != domain.Hash(after.Snapshot.Local) {
				t.Fatal("metadata changed")
			}
		})
	}
}
