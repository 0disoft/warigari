package storage

import (
	"os"
	"path/filepath"
	"testing"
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
	checkout := filepath.Join(root, "Work", "project")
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
}
