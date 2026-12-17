package storage

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"

	"warigari/internal/domain"
)

func TestWorkSessionTransferAndReview(t *testing.T) {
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
	save := func(digest string) (SessionEdit, error) {
		return source.SaveSession(ctx, ws, "Work session", "", digest, "https", []string{id})
	}
	_, err = save("")
	requireCode(t, err, "PLAN_BLOCKED")
	checkout, err := filepath.EvalSymlinks(filepath.Join(root, "Work", "project"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(checkout, "local.txt")); err != nil {
		t.Fatal(err)
	}
	preview, err := save("")
	if err != nil || preview.Applied || preview.Branches[id] != "main" {
		t.Fatalf("preview: %+v %v", preview, err)
	}
	if sessions, err := source.Sessions(ctx); err != nil || len(sessions) != 0 {
		t.Fatal("preview published a session", err)
	}
	gitFixture(t, checkout, "branch", "-m", "renamed")
	_, err = save(preview.Review)
	requireCode(t, err, "PLAN_STALE")
	gitFixture(t, checkout, "branch", "-m", "main")
	result, err := save(preview.Review)
	if err != nil || !result.Applied {
		t.Fatal(err)
	}
	profile := result.Profile.ID
	workspaceFile := filepath.Join(t.TempDir(), "work.code-workspace")
	exported, err := source.EditorWorkspace(ctx, profile, workspaceFile)
	if err != nil || len(exported.Folders) != 1 || filepath.Clean(exported.Folders[0].Path) != filepath.Clean(checkout) {
		t.Fatal(err, exported)
	}
	if _, err = source.EditorWorkspace(ctx, profile, workspaceFile); err == nil {
		t.Fatal("overwrote workspace")
	}

	connectSync(t, source)
	profileSync(t, source, "sync.upload", map[string]any{})
	sessions, err := source.Sessions(ctx)
	if err != nil || len(sessions) != 1 {
		t.Fatal("source session missing", err)
	}
	for _, existing := range []bool{false, true} {
		receiver, destination := syncDevice(t, f)
		connectSync(t, receiver)
		profileSync(t, receiver, "sync.download", map[string]any{"migrateCatalog": true})
		received, err := receiver.Sessions(ctx)
		if err != nil || len(received) != 1 || received[0].Branches[id] != "main" || received[0].CreatedAt != sessions[0].CreatedAt {
			t.Fatalf("received %+v %v", received, err)
		}
		if _, err := receiver.Execute(ctx, change("workspace.attach", ws, map[string]any{"root": destination})); err != nil {
			t.Fatal(err)
		}
		project := filepath.Join(destination, "Work", "project")
		if existing {
			gitFixture(t, destination, "clone", f.Project, project)
			gitFixture(t, project, "remote", "set-url", "origin", "https://github.com/developer/project.git")
			if err := os.WriteFile(filepath.Join(project, "draft"), []byte("keep"), 0600); err != nil {
				t.Fatal(err)
			}
		}
		review, err := receiver.ReviewProfileOverview(ctx, profile)
		if err != nil {
			t.Fatal(err)
		}
		if existing {
			checkouts := review.Rows[0].Checkouts
			if len(checkouts) != 1 || checkouts[0].Dirty == nil || !*checkouts[0].Dirty {
				t.Fatalf("missing local work warning: %+v", checkouts)
			}
		}
		run := profileJob(t, receiver, profile, review.Review)
		if len(run.Items) != 1 || run.Items[0].State != "succeeded" {
			t.Fatalf("restore: %+v", run)
		}
		verified, err := receiver.Environment(ctx, ws, EnvironmentOptions{Profile: profile}, environmentFixtureTools())
		if err != nil || verified.Ready != 1 || verified.Checks[0].Expected != result.Profile.Current().Entries[0].Commit || verified.Checks[0].Dirty == nil || *verified.Checks[0].Dirty != existing {
			t.Fatalf("post-restore verification: %+v %v", verified, err)
		}
		if gitFixture(t, project, "rev-parse", "HEAD") != result.Profile.Current().Entries[0].Commit {
			t.Fatal("wrong HEAD")
		}
		if existing {
			if b, err := os.ReadFile(filepath.Join(project, "draft")); err != nil || string(b) != "keep" {
				t.Fatal("lost draft")
			}
		}
	}

	t.Run("conflicting session blocks publication", func(t *testing.T) {
		ctx := t.Context()
		session := sessions[0]
		name := sessionFile(profile, session.Revision)
		remote := func() string { return gitFixture(t, f.Catalog, "show", "main:"+name) }
		original := remote()

		// An unrelated edit must still publish when both copies agree.
		add := func(name string) {
			t.Helper()
			job := context.WithValue(ctx, approvedJobContextKey{}, domain.ID("req"))
			if _, err := source.Execute(job, change("category.add", ws, map[string]any{"name": name, "parentId": nil})); err != nil {
				t.Fatal(err)
			}
		}
		add("Shared")
		pushes := f.Pushes
		profileSync(t, source, "sync.upload", map[string]any{})
		if f.Pushes != pushes+1 || remote() != original {
			t.Fatal("matching session was not preserved across a catalog upload")
		}
		head := gitFixture(t, f.Catalog, "rev-parse", "main")
		pushes = f.Pushes
		session.Branches = map[string]string{id: "local-branch"}
		local, err := domain.Encode(session)
		if err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(source.Directory, "sessions", name)
		if err := os.WriteFile(file, local, 0600); err != nil {
			t.Fatal(err)
		}
		add("Local")
		plan, err := source.SyncPrepare(ctx, change("sync.upload", "", map[string]any{}), true)
		if err != nil || plan.State != "ready" {
			t.Fatalf("expected a catalog edit ready for upload: %s, %v", plan.State, err)
		}
		approved := context.WithValue(ctx, approvedJobContextKey{}, domain.ID("req"))
		op, err := source.SyncApply(approved, plan, domain.ID("req"), domain.Hash("session conflict"))
		if err != nil || op.State != "failed" || op.Error == nil || op.Error.Code != "PATH_CONFLICT" || op.Commit != "" {
			t.Fatalf("expected a recorded conflict before push: %s %+v %s %v", op.State, op.Error, op.Commit, err)
		}
		if f.Pushes != pushes || gitFixture(t, f.Catalog, "rev-parse", "main") != head || remote() != original {
			t.Fatal("conflicting session reached the remote")
		}
		if got, err := os.ReadFile(file); err != nil || !bytes.Equal(got, local) {
			t.Fatal("conflicting local session was lost", err)
		}
	})
}
