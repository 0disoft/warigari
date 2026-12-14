package storage

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"warigari/internal/adapters/discovery"
	"warigari/internal/adapters/gitclient"
	"warigari/internal/domain"
)

func TestGitLabLocalMappingRestoreAndClone(t *testing.T) {
	ctx := context.Background()
	store, root, workspaceID, repo := gitWorkspace(t)
	project := "org/tools/project"
	remoteURL := "https://gitlab.com/" + project + ".git"
	old := ""
	dir := filepath.Join(root, "project")
	remote := gitFixture(t, dir, "remote", "get-url", "origin")
	gitFixture(t, dir, "remote", "set-url", "origin", remoteURL)
	before, err := store.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}

	mapping, err := store.GitLabProject(ctx, workspaceID, repo, &project, &old)
	if err != nil || mapping.Project != project {
		t.Fatalf("mapping = %+v: %v", mapping, err)
	}
	after, err := store.Load(ctx)
	if err != nil || before.Snapshot.CatalogRevision() != after.Snapshot.CatalogRevision() || before.Snapshot.Local.Revision != after.Snapshot.Local.Revision {
		t.Fatalf("GitLab mapping modified the shared snapshot: %v", err)
	}
	wrong := "other/project"
	_, err = store.GitLabProject(ctx, workspaceID, repo, &wrong, &old)
	requireCode(t, err, "PLAN_STALE")
	_, err = store.GitLabProject(ctx, workspaceID, repo, &wrong, &project)
	requireCode(t, err, "BINDING_AMBIGUOUS")

	// Simulate an imported entry without a native binding on the new device.
	if err := store.locked(ctx, true, func(data *os.Root) error {
		view, err := store.loadBase(data, false)
		if err != nil {
			return err
		}
		target := domain.Clone(view.Snapshot)
		_, local := target.Find(workspaceID)
		local.Bindings = []domain.Binding{}
		target.Refresh()
		return store.commit(data, view, target)
	}); err != nil {
		t.Fatal(err)
	}
	existing := filepath.Join(root, "existing")
	if err := os.Rename(dir, existing); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(existing, "draft"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	saved, err := store.RestoreProjects(ctx, workspaceID, &old, []string{repo})
	if err != nil {
		t.Fatal(err)
	}
	review, err := store.ReviewSavedRestore(ctx, workspaceID, saved.Revision)
	if err != nil || len(review.Projects) != 1 || review.Projects[0].Action != "existing" {
		t.Fatalf("existing checkout review = %+v: %v", review, err)
	}
	found, err := store.Scan(ctx, workspaceID, discovery.Options{RepositoryID: repo})
	if err != nil {
		t.Fatal(err)
	}
	matched := false
	for _, candidate := range found.Candidates {
		if candidate.Path == "existing" && candidate.Checkout != nil {
			matched = true
		}
	}
	if !matched {
		t.Fatal("single-project review missed the GitLab checkout")
	}
	args := map[string]any{"repositoryId": repo, "relativePath": "existing"}
	gitFixture(t, existing, "remote", "set-url", "origin", "https://gitlab.com/other/project.git")
	blocked, err := store.Prepare(ctx, change("repo.bind", workspaceID, args), false)
	if err != nil || blocked.Plan.State != "blocked" {
		t.Fatalf("mismatched binding was not blocked: %+v %v", blocked.Plan, err)
	}
	gitFixture(t, existing, "remote", "set-url", "origin", remoteURL)
	if _, err := store.Execute(ctx, change("repo.bind", workspaceID, args)); err != nil {
		t.Fatal(err)
	}
	if draft, err := os.ReadFile(filepath.Join(existing, "draft")); err != nil || string(draft) != "keep" {
		t.Fatal("draft lost", err)
	}

	// A separate empty workspace uses the ordinary saved-plan and staging path.
	fresh, freshRoot, freshWorkspace := registeredFixture(t)
	if err := fresh.locked(ctx, true, func(data *os.Root) error {
		view, err := fresh.loadBase(data, false)
		if err != nil {
			return err
		}
		target := domain.Clone(view.Snapshot)
		w, _ := target.Find(freshWorkspace)
		w.Repositories = append(w.Repositories, domain.Repository{ID: repo, DirectoryName: "fresh"})
		target.Refresh()
		return fresh.commit(data, view, target)
	}); err != nil {
		t.Fatal(err)
	}
	noMapping, err := fresh.GitLabProject(ctx, freshWorkspace, repo, nil, nil)
	if err != nil || noMapping.Project != "" {
		t.Fatal("device-local mapping transferred", err)
	}
	assertAction := func(want string) {
		t.Helper()
		page, e := fresh.SyncPlacements(ctx, SyncPlacementQuery{Page: 1})
		if e != nil || len(page.Page.Rows) != 1 || page.Page.Rows[0].Action != want {
			t.Fatalf("expected %s, got %+v %v", want, page.Page, e)
		}
	}
	assertAction("local-binding")
	if _, err := fresh.GitLabProject(ctx, freshWorkspace, repo, &project, &old); err != nil {
		t.Fatal(err)
	}
	assertAction("repo.clone")
	clones := 0
	fresh.Git = &gitclient.Client{Run: func(ctx context.Context, command, dir string, args ...string) ([]byte, error) {
		if !slices.Contains(args, "clone") {
			return gitclient.Execute(ctx, command, dir, args...)
		}
		clones++
		if len(args) < 2 || args[len(args)-2] != remoteURL {
			return nil, fmt.Errorf("unexpected clone route")
		}
		args[len(args)-2] = remote
		raw, err := gitclient.Execute(ctx, command, dir, args...)
		if err == nil {
			gitFixture(t, dir, "remote", "set-url", "origin", remoteURL)
		}
		return raw, err
	}}
	selectRepo := map[string]any{"repositoryIds": []string{repo}}
	makePlan := func() GitPlan {
		t.Helper()
		plan, err := fresh.GitPrepare(ctx, change("repo.clone", freshWorkspace, selectRepo), true)
		if err != nil || len(plan.Targets) != 1 || plan.Targets[0].GitLab != project || plan.Targets[0].Error != nil {
			t.Fatalf("clone plan: %+v %v", plan.Targets, err)
		}
		return plan
	}
	stale := makePlan()
	if _, err := fresh.GitLabProject(ctx, freshWorkspace, repo, &wrong, &project); err != nil {
		t.Fatal(err)
	}
	_, err = fresh.GitApply(ctx, stale, domain.ID("req"), domain.Hash("stale"))
	requireCode(t, err, "PLAN_STALE")
	if clones != 0 {
		t.Fatal("stale plan reached clone")
	}
	if _, err := fresh.GitLabProject(ctx, freshWorkspace, repo, &project, &wrong); err != nil {
		t.Fatal(err)
	}
	plan := makePlan()
	if _, err := os.Stat(filepath.Join(freshRoot, "fresh")); !os.IsNotExist(err) {
		t.Fatal("plan changed the destination")
	}
	batch, err := fresh.GitApply(ctx, plan, domain.ID("req"), domain.Hash("apply"))
	if err != nil || batch.State != "succeeded" || clones != 1 {
		t.Fatalf("clone batch = %+v: %v", batch.Items, err)
	}
	if file, err := os.ReadFile(filepath.Join(freshRoot, "fresh", "file")); err != nil || string(file) != "preserve" {
		t.Fatalf("cloned file missing: %v", err)
	}
}

func TestGitLabFilePlansRejectChangedRemote(t *testing.T) {
	ctx := context.Background()
	s, root, workspace, repository := gitWorkspace(t)
	original := "org/tools/project"
	other := "other/tools/project"
	empty := ""
	url := func(project string) string { return "https://gitlab.com/" + project + ".git" }
	checkout := filepath.Join(root, "project")
	gitFixture(t, checkout, "remote", "set-url", "origin", url(original))
	if _, err := s.GitLabProject(ctx, workspace, repository, &original, &empty); err != nil {
		t.Fatal(err)
	}
	checkBlocked := func(c Change) {
		t.Helper()
		plan, err := s.Prepare(ctx, c, false)
		if err != nil || plan.Plan.State != "blocked" || len(plan.File.Steps) != 0 {
			t.Errorf("%s: expected a blocked plan with no file steps, got %s: %v", c.Command, plan.Plan.State, err)
		}
	}
	gitFixture(t, checkout, "remote", "set-url", "origin", url(other))
	checkBlocked(change("repo.rename", workspace, map[string]any{"repositoryId": repository, "directoryName": "renamed"}))
	removal := map[string]any{"repositoryId": repository, "removalPolicy": "quarantine", "acknowledgeRisk": true}
	checkBlocked(change("repo.remove", workspace, removal))

	gitFixture(t, checkout, "remote", "set-url", "origin", url(original))
	receipt, err := s.Execute(ctx, change("repo.remove", workspace, removal))
	if err != nil {
		t.Fatal(err)
	}
	quarantined := filepath.Join(root, ".warigari", "trash", receipt.OperationID, repository)
	restore := map[string]any{"operationId": receipt.OperationID, "entityId": repository}
	gitFixture(t, quarantined, "remote", "set-url", "origin", url(other))
	plan, err := s.Prepare(ctx, change("trash.restore", workspace, restore), false)
	requireCode(t, err, "BINDING_AMBIGUOUS")
	if plan.Plan.State != "blocked" || plan.File == nil || len(plan.File.Steps) != 0 {
		t.Fatalf("expected no file steps for a mismatched quarantine, got %s", plan.Plan.State)
	}

	gitFixture(t, quarantined, "remote", "set-url", "origin", url(original))
	if _, err := s.Execute(ctx, change("trash.restore", workspace, restore)); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(filepath.Join(checkout, "file")); err != nil || string(raw) != "preserve" {
		t.Fatalf("restored checkout did not preserve its files: %v", err)
	}
}

func TestGitLabRootReconciliationRejectsChangedRemote(t *testing.T) {
	ctx := context.Background()
	s, root, workspace, repository := gitWorkspace(t)
	project, empty := "org/tools/project", ""
	url := "https://gitlab.com/" + project + ".git"
	gitFixture(t, filepath.Join(root, "project"), "remote", "set-url", "origin", url)
	if _, err := s.GitLabProject(ctx, workspace, repository, &project, &empty); err != nil {
		t.Fatal(err)
	}
	relocated := filepath.Join(t.TempDir(), "relocated")
	if err := os.Rename(root, relocated); err != nil {
		t.Fatal(err)
	}
	checkout := filepath.Join(relocated, "project")
	gitFixture(t, checkout, "remote", "set-url", "origin", "https://gitlab.com/different/project.git")
	c := change("workspace.set-root", workspace, map[string]any{"root": relocated, "reconcileBindings": true})
	_, err := s.Prepare(ctx, c, false)
	requireCode(t, err, "BINDING_AMBIGUOUS")
	gitFixture(t, checkout, "remote", "set-url", "origin", url)
	c = change("workspace.set-root", workspace, c.Arguments)
	if _, err := s.Execute(ctx, c); err != nil {
		t.Fatal(err)
	}
	view, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	canonical, err := filepath.EvalSymlinks(relocated)
	if err != nil {
		t.Fatal(err)
	}
	_, local := view.Snapshot.Find(workspace)
	if local == nil || local.Root != canonical || binding(local, repository) == nil {
		t.Fatalf("the matching checkout was not preserved at the new root: %+v", local)
	}
}

func TestGitLabCloneAvailabilityAcrossViews(t *testing.T) {
	ctx := t.Context()
	s, _, ws := registeredFixture(t)
	id := domain.ID("repo")
	project := "org/tools/project"
	if err := s.locked(ctx, true, func(root *os.Root) error {
		v, e := s.loadBase(root, false)
		if e != nil {
			return e
		}
		next := domain.Clone(v.Snapshot)
		w, _ := next.Find(ws)
		w.Repositories = []domain.Repository{{ID: id, DirectoryName: "project"}}
		next.Catalog = domain.UpgradeCatalog(next.Catalog, map[string]string{id: project})
		next.Refresh()
		return s.commit(root, v, next)
	}); err != nil {
		t.Fatal(err)
	}
	plan, err := s.GitPrepare(ctx, change("repo.clone", ws, map[string]any{"repositoryIds": []string{id}}), false)
	if err != nil || plan.Plan.State != "ready" || len(plan.Targets) != 1 || plan.Targets[0].GitLab != project {
		t.Fatalf("plan: %+v %v", plan, err)
	}
	inventory, err := s.RestoreInventory(ctx, ws, "", 1, false, nil)
	if err != nil || len(inventory.Repositories) != 1 || !inventory.Repositories[0].Clonable || inventory.Repositories[0].State != "pending" {
		t.Errorf("inventory: %+v %v", inventory, err)
	}
	placements, err := s.SyncPlacements(ctx, SyncPlacementQuery{Kind: "repo.clone", Page: 1})
	if err != nil || placements.Page == nil || len(placements.Page.Rows) != 1 || placements.Page.Rows[0].EntityID != id {
		t.Errorf("placements: %+v %v", placements.Page, err)
	}
	status, err := s.SyncStatus(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pending := status["pendingPlacements"].([]any)
	if len(pending) != 1 || pending[0].(map[string]any)["clonable"] != true {
		t.Errorf("status: %+v", pending)
	}
}
