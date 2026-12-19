package storage

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"warigari/internal/domain"
)

func TestRepoBindResolutionPersistsAReadablePlan(t *testing.T) {
	ctx := context.Background()
	store, root, workspace := registeredFixture(t)
	original := filepath.Join(root, "Repository")
	initRepository(t, original)
	if _, err := store.Execute(ctx, change("repo.add", workspace, map[string]any{
		"relativePath": "Repository", "categoryId": nil,
	})); err != nil {
		t.Fatal(err)
	}
	view, err := store.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	catalog, _ := view.Snapshot.Find(workspace)
	repoID := catalog.Repositories[0].ID
	if err := os.Rename(original, filepath.Join(root, "Relocated")); err != nil {
		t.Fatal(err)
	}

	blocked, err := store.Prepare(ctx, change("repo.bind", workspace, map[string]any{
		"repositoryId": repoID, "relativePath": "Repository",
	}), true)
	if err != nil || blocked.Plan.State != "blocked" {
		t.Fatalf("expected blocked binding, got %q (%v)", blocked.Plan.State, err)
	}
	resolved, err := store.Resolve(ctx, blocked.Plan.ID, domain.ID("req"), domain.Hash("alternate binding"),
		[]map[string]any{{
			"conflictId": blocked.Plan.Conflicts[0].(map[string]any)["id"],
			"choice":     "choose-placement", "relativePath": "Relocated",
			"name": "Repository", "parentId": nil,
		}}, true)
	if err != nil || resolved.Plan.State != "ready" {
		t.Fatalf("expected ready binding, got %q (%v)", resolved.Plan.State, err)
	}
	if _, err := store.Plans(ctx); err != nil {
		t.Fatalf("resolved binding made the plan store unreadable: %v", err)
	}
	if _, err := store.Apply(ctx, resolved.Plan.ID, domain.ID("req"), domain.Hash("apply binding"), workspace); err != nil {
		t.Fatal(err)
	}
	view, err = store.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	_, local := view.Snapshot.Find(workspace)
	if bound := binding(local, repoID); bound == nil || bound.ActualPath != "Relocated" {
		t.Fatalf("repository was not bound to the chosen path: %+v", bound)
	}
}

func TestInapplicablePlacementFieldDoesNotPersistAnInvalidPlan(t *testing.T) {
	ctx := context.Background()
	store, root, workspace := registeredFixture(t)
	if err := os.Mkdir(filepath.Join(root, "Occupied"), 0700); err != nil {
		t.Fatal(err)
	}
	blocked, err := store.Prepare(ctx, change("category.add", workspace, map[string]any{
		"name": "Occupied", "parentId": nil,
	}), true)
	if err != nil || blocked.Plan.State != "blocked" {
		t.Fatalf("expected a blocked category plan, got %q (%v)", blocked.Plan.State, err)
	}
	_, err = store.Resolve(ctx, blocked.Plan.ID, domain.ID("req"), domain.Hash("invalid category field"),
		[]map[string]any{{
			"conflictId": blocked.Plan.Conflicts[0].(map[string]any)["id"],
			"choice":     "choose-placement", "name": "New", "relativePath": "Unused",
		}}, true)
	if err == nil {
		t.Fatal("resolution accepted a field that the category command does not support")
	}
	plans, err := store.Plans(ctx)
	if err != nil || len(plans) < 1 {
		t.Fatalf("existing plans are unreadable: %v", err)
	}
}

func TestBlockedFixedLocationPlansOfferOnlySkip(t *testing.T) {
	ctx := t.Context()
	check := func(s *Store, request Change) {
		t.Helper()
		blocked, err := s.Prepare(ctx, request, true)
		if err != nil || blocked.Plan.State != "blocked" || len(blocked.Plan.Conflicts) != 1 {
			t.Fatalf("%s: expected blocked plan, got %+v %v", request.Command, blocked.Plan, err)
		}
		conflict := blocked.Plan.Conflicts[0].(map[string]any)
		if domain.Hash(conflict["choices"]) != domain.Hash([]string{"skip"}) {
			t.Errorf("%s: unexpected choices: %v", request.Command, conflict["choices"])
		}
		skipped, err := s.Resolve(ctx, blocked.Plan.ID, domain.ID("req"), domain.Hash(blocked.Plan.ID),
			[]map[string]any{{"conflictId": conflict["id"], "choice": "skip"}}, false, request.WorkspaceID)
		if err != nil || skipped.Plan.State != "ready" || !skipped.File.Skip || len(skipped.File.Steps) != 0 {
			t.Fatalf("%s: skip did not produce a no-op plan: %+v %v", request.Command, skipped.Plan, err)
		}
	}

	s, _, ws, repo := gitWorkspace(t)
	check(s, change("repo.remove", ws, map[string]any{"repositoryId": repo, "removalPolicy": "quarantine"}))
	check(s, change("workspace.remove", ws, map[string]any{"removalPolicy": "quarantine"}))

	unbound, root, workspace, ids := cloneParentFixture(t, syncRemotes(t))
	check(unbound, change("repo.place", workspace, map[string]any{"repositoryId": ids[0]}))
	view, err := unbound.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	w, _ := view.Snapshot.Find(workspace)
	category := w.Categories[0]
	if err := os.WriteFile(filepath.Join(root, category.Name), []byte("occupied"), 0600); err != nil {
		t.Fatal(err)
	}
	check(unbound, change("category.place", workspace, map[string]any{"categoryId": category.ID}))
}
