package storage

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"warigari/internal/domain"
)

func TestWorkSessionTransferAndReview(t *testing.T) {
	ctx := t.Context()
	f := syncRemotes(t)
	source, root := syncDevice(t, f)
	ws, _, id := sourceCatalog(t, source, root, f)
	before, err := source.GroupedHandoff(ctx, ws, []string{id}, "https")
	if err != nil || !before.MigrationRequired || len(before.Groups) != 0 {
		t.Fatal(before, err)
	}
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
	revision := result.Profile.Current().Revision
	compare := func(t *testing.T, store *Store, state string, snap *SessionSnapshot) SessionComparison {
		t.Helper()
		run := store.Git.Run
		pushes := f.Pushes
		store.Git.Run = func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
			if tool != "git" {
				t.Errorf("unexpected tool: %s", tool)
			}
			for _, verb := range []string{"clone", "fetch", "push", "checkout", "reset", "update-ref", "switch", "add", "commit", "ls-remote", "pull", "merge", "clean", "restore", "rebase"} {
				if slices.Contains(args, verb) {
					t.Errorf("unexpected comparison command: %v", args)
				}
			}
			return run(ctx, tool, dir, args...)
		}
		defer func() { store.Git.Run = run }()
		report, e := store.CompareSession(ctx, profile, revision, "", snap)
		if pushes != f.Pushes {
			t.Fatal("comparison uploaded changes")
		}
		if e != nil || report.Handoff == nil || report.Handoff.Counts[state] != 1 || len(report.Rows) != 1 || report.Rows[0].HandoffState != state || report.Review != "" {
			t.Fatalf("expected %s: %+v %v", state, report, e)
		}
		if e = store.Validator.CheckTyped("restore-overview", report, nil); e != nil {
			t.Fatal(e)
		}
		return *report.Handoff
	}
	original := compare(t, source, "matched", nil)
	grouped, err := source.GroupedHandoff(ctx, ws, []string{id}, "https")
	if err != nil || len(grouped.Groups) != 1 || grouped.Groups[0].Profile != profile || grouped.Groups[0].Revision != revision || grouped.Groups[0].ID != original.BatchID {
		t.Fatal(grouped, err)
	}
	_, err = source.SaveSessionBatch(ctx, ws, "Changed", "", "", "https", []string{id}, domain.Hash("other"))
	requireCode(t, err, "PLAN_STALE")
	t.Run("offline", func(t *testing.T) {
		target, _ := syncDevice(t, f)
		doc, e := source.ExportWorkspace(ctx, ws, "")
		if e != nil {
			t.Fatal(e)
		}
		raw, e := domain.Encode(doc)
		if e != nil {
			t.Fatal(e)
		}
		plan, e := target.ImportWorkspace(ctx, raw, "")
		if e != nil {
			t.Fatal(e)
		}
		if _, e = target.ImportWorkspace(ctx, raw, plan.Review); e != nil {
			t.Fatal(e)
		}
		if compare(t, target, "unlinked", &original.Snapshot).LocalProfile {
			t.Fatal("offline comparison registered a profile")
		}
		if _, e = target.SetExclusion(ctx, ws, id, "initial", true); e != nil {
			t.Fatal(e)
		}
		compare(t, target, "excluded", &original.Snapshot)
		_, e = target.CompareSession(ctx, profile, domain.Hash("old"), "", &original.Snapshot)
		requireCode(t, e, "PLAN_STALE")
	})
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
		compare(t, receiver, "unlinked", nil)
		if existing {
			gitFixture(t, project, "remote", "set-url", "origin", "https://github.com/developer/different.git")
			compare(t, receiver, "unverified", nil)
			gitFixture(t, project, "remote", "set-url", "origin", "https://github.com/developer/project.git")
		}
		review, err := receiver.ReviewProfileOverview(ctx, profile)
		if err != nil {
			t.Fatal(err)
		}
		if review.SessionProblem != nil || len(review.Rows) != 1 || review.Rows[0].SavedBranch != "main" {
			t.Fatalf("session metadata: %+v", review)
		}
		if !existing && review.Rows[0].Comparison != nil {
			t.Fatal("missing checkout reported history")
		}
		if existing {
			if d := review.Rows[0].Comparison; d == nil || d.Relation != "same" {
				t.Fatalf("expected matching pin, got %+v", d)
			}
			checkouts := review.Rows[0].Checkouts
			if len(checkouts) != 1 || checkouts[0].Dirty == nil || !*checkouts[0].Dirty {
				t.Fatalf("missing local work warning: %+v", checkouts)
			}
		}
		run := profileJob(t, receiver, profile, review.Review)
		if len(run.Items) != 1 || run.Items[0].State != "succeeded" {
			t.Fatalf("restore: %+v", run)
		}
		compare(t, receiver, "matched", nil)
		verified, err := receiver.Environment(ctx, ws, EnvironmentOptions{Profile: profile}, environmentFixtureTools())
		if err != nil || verified.Ready != 1 || verified.Checks[0].Expected != result.Profile.Current().Entries[0].Commit || verified.Checks[0].Dirty == nil || *verified.Checks[0].Dirty != existing {
			t.Fatalf("post-restore verification: %+v %v", verified, err)
		}
		if gitFixture(t, project, "rev-parse", "HEAD") != result.Profile.Current().Entries[0].Commit {
			t.Fatal("wrong HEAD")
		}
		if existing {
			gitFixture(t, project, "checkout", "-b", "device-work")
			gitFixture(t, project, "-c", "user.name=Fixture", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-m", "local only")
			head := gitFixture(t, project, "rev-parse", "HEAD")
			gitFixture(t, project, "branch", "-M", "main")
			compare(t, receiver, "mismatched", nil)
			gitFixture(t, project, "branch", "-m", "device-work")
			compared, err := receiver.ReviewProfileOverview(ctx, profile)
			if err != nil || len(compared.Rows) != 1 {
				t.Fatalf("review: %+v %v", compared, err)
			}
			row := compared.Rows[0]
			if row.State != "attention" || row.CurrentHead != head || row.Revision == head || row.SavedBranch != "main" || row.Comparison == nil || row.Comparison.Relation != "ahead" || row.Comparison.LocalOnly == nil || *row.Comparison.LocalOnly != 1 || len(row.Checkouts) != 1 || row.Checkouts[0].Dirty == nil || !*row.Checkouts[0].Dirty || row.Checkouts[0].Branch == nil || *row.Checkouts[0].Branch != "device-work" {
				t.Fatalf("local work: %+v", row)
			}
			if err = receiver.Validator.CheckTyped("restore-overview", compared, nil); err != nil {
				t.Fatal(err)
			}
			raw, err := receiver.ReviewRestoreProfile(ctx, profile)
			if err != nil || raw.Review != compared.Review || raw.Rows[0].Action != "conflict" {
				t.Fatal("comparison changed approval semantics", err)
			}
			if gitFixture(t, project, "rev-parse", "HEAD") != head {
				t.Fatal("review moved checkout")
			}
			if b, err := os.ReadFile(filepath.Join(project, "draft")); err != nil || string(b) != "keep" {
				t.Fatal("lost draft")
			}
		}
		if !existing {
			edit := func(review string) (RestoreProfileEdit, error) {
				return receiver.EditRestoreProfile(ctx, profile, "Revised", "", review, original.Snapshot.Pins.Entries, false)
			}
			preview, e := edit("")
			if e != nil {
				t.Fatal(e)
			}
			if _, e = edit(preview.Review); e != nil {
				t.Fatal(e)
			}
			_, e = receiver.CompareSession(ctx, profile, revision, "", &original.Snapshot)
			requireCode(t, e, "PLAN_STALE")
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

func TestSessionGroups(t *testing.T) {
	for _, n := range []int{129, 2048} {
		h := Handoff{}
		for i := 0; i < n; i++ {
			id := fmt.Sprintf("repo%04d", i)
			h.Projects = append(h.Projects, HandoffProject{RepositoryID: id, Branch: "main", Head: "commit", Verified: true, State: "ready"})
			h.pins = append(h.pins, domain.RestoreProfileEntry{PlacementID: id, SourceID: "source", Commit: "commit", Role: "origin"})
		}
		h.Groups = sessionGroups(h)
		if len(h.Groups) != (n+127)/128 {
			t.Fatal(len(h.Groups))
		}
		i := 0
		for _, g := range h.Groups {
			if len(g.IDs) > 128 {
				t.Fatal("oversized")
			}
			for _, id := range g.IDs {
				if id != h.Projects[i].RepositoryID {
					t.Fatal(id, i)
				}
				i++
			}
		}
		if i != n {
			t.Fatal(i)
		}
		labels := map[string]string{}
		for _, id := range h.Groups[0].IDs {
			labels[id] = "main"
		}
		rev := domain.NewRestoreProfileRevision("", "first", h.pins[:128])
		slices.Reverse(h.pins)
		slices.Reverse(h.Projects)
		if domain.Hash(sessionGroups(h)) != domain.Hash(h.Groups) {
			t.Fatal("ordering changed")
		}
		matchSavedGroups(&h, []WorkSession{{ProfileID: "first", Revision: rev.Revision, Branches: labels}}, map[string]domain.RestoreProfileRevision{"first": rev})
		if h.Groups[0].Profile != "first" || h.Groups[0].Revision != rev.Revision || h.Groups[1].Profile != "" {
			t.Fatal("retry lost progress")
		}
		h.Projects[0].Verified = false
		h.Projects[1].State = "dirty"
		h.Projects[2].State = "diverged"
		h.Projects[3].Head = "changed"
		total := 0
		for _, g := range sessionGroups(h) {
			total += len(g.IDs)
		}
		if total != n-4 {
			t.Fatal(total)
		}
	}
}
