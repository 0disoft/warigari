package storage

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"warigari/internal/domain"
)

func TestSetupReconnectAndResume(t *testing.T) {
	s, dir, ws, id, _ := handoffFixture(t)
	ctx := t.Context()
	tools := environmentFixtureTools()
	if err := setPinnedFixtureCatalog(t, s, ws, true); err != nil {
		t.Fatal(err)
	}
	r, err := s.PlanSetup(ctx, SetupInput{Workspace: ws, Mode: "reconnect"}, tools)
	if err != nil || r.Approval != "bind" {
		t.Fatalf("%+v %v", r, err)
	}
	store, err := New(s.Directory, s.Validator)
	if err != nil {
		t.Fatal(err)
	}
	store.Git = s.Git
	resumed, err := store.ContinueSetup(ctx, r.ID, "resume", "", tools)
	if err != nil || r.Review != resumed.Review {
		t.Fatalf("%+v %v", resumed, err)
	}
	detailed, err := store.ContinueSetup(WithSetupPlacements(ctx), r.ID, "resume", "", tools)
	if err != nil || len(resumed.Placements) != 0 || detailed.Review != r.Review || len(detailed.Placements) != 1 || detailed.Placements[0].Next.Kind != "choose-checkout" || detailed.Placements[0].RepositoryID != id {
		t.Fatal(err, detailed.Placements)
	}
	if err = store.Validator.CheckTyped("setup", detailed, nil); err != nil {
		t.Fatal(err)
	}
	job := context.WithValue(ctx, approvedJobContextKey{}, domain.ID("req"))
	result, err := store.ContinueSetup(job, r.ID, "apply", r.Review, tools)
	if err != nil || !result.Ready || len(result.Plans) != 1 || len(result.Jobs) != 1 {
		t.Fatalf("%+v %v", result, err)
	}
	_, err = s.ContinueSetup(job, r.ID, "apply", r.Review, tools)
	requireCode(t, err, "PLAN_STALE")
	check, err := s.PlanSetup(ctx, SetupInput{Workspace: ws, Mode: "selected", IDs: []string{id}, Names: []string{"MISSING_TOKEN"}}, tools)
	if err != nil || check.Ready || check.Stage != "credentials" {
		t.Fatalf("%+v %v", check, err)
	}
	cancelled, err := s.ContinueSetup(ctx, r.ID, "cancel", "", tools)
	if err != nil || !cancelled.Cancelled {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		t.Fatal(err)
	}
}
func TestSetupEmptyRoot(t *testing.T) {
	s, dir, ws, _, bare := handoffFixture(t)
	run := s.Git.Run
	s.Git.Run = func(ctx context.Context, tool, cwd string, args ...string) ([]byte, error) {
		if tool == "git" && (slices.Contains(args, "clone") || slices.Contains(args, "fetch")) {
			args = append([]string{"-c", "protocol.allow=never", "-c", "protocol.file.allow=always", "-c", fixtureRewrite(bare, "https://github.com/fixture/project.git")}, args...)
		}
		return run(ctx, tool, cwd, args...)
	}
	ctx := t.Context()
	tools := environmentFixtureTools()
	if err := setPinnedFixtureCatalog(t, s, ws, true); err != nil {
		t.Fatal(err)
	}
	r, err := s.PlanSetup(ctx, SetupInput{Workspace: ws, Mode: "reconnect"}, tools)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(dir, filepath.Join(filepath.Dir(filepath.Dir(dir)), "saved-project")); err != nil {
		t.Fatal(err)
	}
	_, err = s.ContinueSetup(ctx, r.ID, "apply", r.Review, tools)
	requireCode(t, err, "PLAN_STALE")
	resumed, err := s.ContinueSetup(ctx, r.ID, "resume", "", tools)
	if err != nil || resumed.Review != "" || resumed.Stage != "checkout" {
		t.Fatalf("%+v %v", resumed, err)
	}
	all, err := s.PlanSetup(ctx, SetupInput{Workspace: ws, Mode: "all"}, tools)
	if err != nil || all.Approval != "clone" {
		t.Fatalf("%+v %v", all, err)
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("planning created a project")
	}

	job := context.WithValue(ctx, approvedJobContextKey{}, domain.ID("req"))
	result, err := s.ContinueSetup(job, all.ID, "apply", all.Review, tools)
	if err != nil || !result.Ready {
		t.Fatalf("%+v %v", result, err)
	}
	if b, err := os.ReadFile(filepath.Join(dir, "file")); err != nil || string(b) != "preserve" {
		t.Fatal("missing cloned contents", err)
	}
}

func TestSetupSessionAndRuntime(t *testing.T) {
	ctx := t.Context()
	f := syncRemotes(t)
	source, root := syncDevice(t, f)
	ws, _, id := sourceCatalog(t, source, root, f)
	migration, err := source.MigrateLocalCatalog(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := source.MigrateLocalCatalog(ctx, migration.Review); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "Work", "project", "local.txt")); err != nil {
		t.Fatal(err)
	}
	save := func(review string) SessionEdit {
		edit, err := source.SaveSession(ctx, ws, "Laptop", "", review, "https", []string{id})
		if err != nil {
			t.Fatal(err)
		}
		return edit
	}
	session := save(save("").Review)
	connectSync(t, source)
	profileSync(t, source, "sync.upload", map[string]any{})
	s, dest := syncDevice(t, f)
	connectSync(t, s)
	profileSync(t, s, "sync.download", map[string]any{"migrateCatalog": true})
	tools := environmentFixtureTools()
	catalog, err := s.PlanSetup(ctx, SetupInput{Workspace: ws, Mode: "catalog"}, tools)
	if err != nil || catalog.Stage != "complete" || catalog.Ready {
		t.Fatalf("%+v %v", catalog, err)
	}
	r, err := s.PlanSetup(ctx, SetupInput{Workspace: ws, Mode: "session", Profile: session.Profile.ID}, tools)
	if err != nil || r.Stage != "root" {
		t.Fatalf("%+v %v", r, err)
	}
	if _, err := s.Execute(ctx, change("workspace.attach", ws, map[string]any{"root": dest})); err != nil {
		t.Fatal(err)
	}
	step := func(action, review string) SetupReport {
		job := context.WithValue(ctx, approvedJobContextKey{}, domain.ID("req"))
		result, err := s.ContinueSetup(job, r.ID, action, review, tools)
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	preview := step("resume", "")
	record, err := s.SetupProgress(ctx, r.ID)
	if err != nil || len(record.Batches) != 1 || record.Batches[0].Revision != "" {
		t.Fatal("v1 record contains comparison metadata", record, err)
	}
	comparison, err := s.CompareSession(ctx, session.Profile.ID, session.Profile.Current().Revision, r.ID, nil)
	if err != nil || comparison.Handoff == nil || comparison.Handoff.SetupState != "review" {
		t.Fatal("missing setup revision evidence", comparison, err)
	}
	if err = os.Remove(filepath.Join(s.Directory, setupPath(r.ID)+".revisions")); err != nil {
		t.Fatal(err)
	}
	_, err = s.CompareSession(ctx, session.Profile.ID, session.Profile.Current().Revision, r.ID, nil)
	requireCode(t, err, "PLAN_STALE")
	if preview.Approval != "profile" {
		t.Fatalf("%+v", preview)
	}
	detailed, err := s.ContinueSetup(WithSetupPlacements(ctx), r.ID, "resume", "", tools)
	if err != nil || detailed.Review != preview.Review || len(detailed.Placements) != 1 || detailed.Placements[0].Next.Kind != "preview-clone" || detailed.Placements[0].Revision != session.Profile.Current().Entries[0].Commit {
		t.Fatal(err, detailed.Placements)
	}
	restored := step("apply", preview.Review)
	if !restored.Ready || restored.Checks[0].Expected != session.Profile.Current().Entries[0].Commit {
		t.Fatalf("%+v", restored)
	}
	if err := os.WriteFile(filepath.Join(dest, "Work", "project", ".node-version"), []byte("22.14.0"), 0600); err != nil {
		t.Fatal(err)
	}
	installed := ""
	tools.Managed = func(context.Context, string, string, string, string) string { return installed }
	tools.Install = func(_ context.Context, manager, dest, name, version string) error {
		if installed != "" || name != "node" || version != "22.14.0" {
			t.Fatalf("unexpected install %s@%s", name, version)
		}
		installed = "managed/node"
		return nil
	}
	runtime := step("resume", "")
	if runtime.Approval != "runtime" || installed != "" {
		t.Fatalf("%+v", runtime)
	}
	if !step("apply", runtime.Review).Ready || installed == "" || !step("verify", "").Ready {
		t.Fatal("runtime was not reverified")
	}
}
