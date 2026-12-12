package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	syncatomic "sync/atomic"
	"testing"

	"warigari/internal/domain"
)

func TestRestoreProfileAcrossDevicesReusesAndResumes(t *testing.T) {
	ctx := t.Context()
	f := syncRemotes(t)
	source, firstRoot := syncDevice(t, f)
	firstWS, _, first := sourceCatalog(t, source, firstRoot, f)
	secondRoot := t.TempDir()
	second, err := source.Execute(ctx, change("workspace.create", "", map[string]any{"name": "Testing", "root": secondRoot}))
	if err != nil {
		t.Fatal(err)
	}
	secondWS := second.WorkspaceID
	gitFixture(t, secondRoot, "clone", f.Project, "fixture")
	gitFixture(t, filepath.Join(secondRoot, "fixture"), "remote", "set-url", "origin", "https://github.com/developer/project.git")
	if _, err := source.Execute(ctx, change("repo.add", secondWS, map[string]any{"relativePath": "fixture", "categoryId": nil})); err != nil {
		t.Fatal(err)
	}
	upstreamRemote := filepath.Join(t.TempDir(), "upstream.git")
	gitFixture(t, secondRoot, "init", "--bare", "--initial-branch=main", upstreamRemote)
	secondCheckout := filepath.Join(secondRoot, "fixture")
	if err := os.WriteFile(filepath.Join(secondCheckout, "upstream.txt"), []byte("upstream-only revision"), 0600); err != nil {
		t.Fatal(err)
	}
	gitFixture(t, secondCheckout, "add", "upstream.txt")
	gitFixture(t, secondCheckout, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-m", "Upstream-only change")
	upstreamCommit := gitFixture(t, secondCheckout, "rev-parse", "HEAD")
	gitFixture(t, secondCheckout, "push", upstreamRemote, "HEAD:refs/heads/main")
	legacy, err := source.CaptureRestoreManifest(ctx, firstWS, []string{first})
	if err != nil || legacy.Version != 1 {
		t.Fatalf("legacy manifest: %+v, %v", legacy, err)
	}
	migration, err := source.MigrateLocalCatalog(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := source.MigrateLocalCatalog(ctx, migration.Review); err != nil {
		t.Fatal(err)
	}
	view, err := source.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	workspace, _ := view.Snapshot.Find(secondWS)
	secondID := workspace.Repositories[0].ID
	origin := &domain.ProjectRemote{Provider: "github", Project: "developer/project"}
	upstream := &domain.ProjectRemote{Provider: "github", Project: "original/project"}
	reviewed, err := source.ChangeCatalogSource(ctx, firstWS, first, "", origin, upstream, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := source.ChangeCatalogSource(ctx, firstWS, first, "", origin, upstream, reviewed.Review); err != nil {
		t.Fatal(err)
	}
	shared, err := source.ChangeCatalogSource(ctx, secondWS, secondID, first, nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := source.ChangeCatalogSource(ctx, secondWS, secondID, first, nil, nil, shared.Review); err != nil {
		t.Fatal(err)
	}
	raw, _ := json.Marshal(legacy)
	pins, err := source.RestoreProfilePins(ctx, firstWS, raw, nil, false)
	if err != nil || len(pins) != 1 || pins[0].SourceID != shared.Source.ID {
		t.Fatalf("explicit legacy import: %+v, %v", pins, err)
	}
	initialSelection := ""
	if _, err := source.RestoreProjectMetadata(ctx, firstWS, &initialSelection, []string{first}); err != nil {
		t.Fatal(err)
	}
	fromSelection, err := source.RestoreProfilePins(ctx, firstWS, nil, nil, true)
	if err != nil || !slices.Equal(pins, fromSelection) {
		t.Fatalf("saved selection import: %+v, %v", fromSelection, err)
	}
	bundle, err := source.ExportWorkspaceBundle(ctx, firstWS, "", []string{first}, nil, "https")
	if err != nil {
		t.Fatal(err)
	}
	bundleBytes, err := domain.Encode(bundle)
	if err != nil {
		t.Fatal(err)
	}
	fromBundle, err := source.RestoreProfilePins(ctx, "", nil, bundleBytes, false)
	if err != nil || !slices.Equal(pins, fromBundle) {
		t.Fatalf("workspace bundle import: %+v, %v", fromBundle, err)
	}
	edit, err := source.EditRestoreProfile(ctx, "", "Development", "", "", pins, false)
	if err != nil || edit.Applied {
		t.Fatalf("new profile preview: %+v, %v", edit, err)
	}
	created, err := source.EditRestoreProfile(ctx, "", "Development", "", edit.Review, pins, false)
	if err != nil || !created.Applied {
		t.Fatalf("new profile: %+v, %v", created, err)
	}
	id := created.Profile.ID
	old := created.Profile.Current().Revision
	next := []domain.RestoreProfileEntry{{PlacementID: secondID, SourceID: shared.Source.ID, Role: "upstream", Commit: upstreamCommit}}
	appended, err := source.EditRestoreProfile(ctx, id, "Development", "", "", next, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := source.EditRestoreProfile(ctx, id, "Development", "", appended.Review, next, true); err != nil {
		t.Fatal(err)
	}
	earlier, err := source.EditRestoreProfile(ctx, id, "", old, "", nil, false)
	if err != nil || len(earlier.Profile.Current().Entries) != 1 || len(earlier.Profile.Revisions) != 3 {
		t.Fatalf("rollback preview: %+v, %v", earlier, err)
	}
	reuse, err := source.ReviewRestoreProfile(ctx, id)
	if err != nil || len(reuse.Rows) != 2 || slices.ContainsFunc(reuse.Rows, func(row RestoreProfileRow) bool { return row.Action != "reuse" }) {
		t.Fatalf("existing checkouts were not reused: %+v, %v", reuse, err)
	}
	connectSync(t, source)
	profileSync(t, source, "sync.upload", map[string]any{})
	legacyClone := t.TempDir()
	gitFixture(t, legacyClone, "clone", f.Catalog, "catalog")
	legacyClone = filepath.Join(legacyClone, "catalog")
	catalogPath := filepath.Join(legacyClone, "catalog.json")
	layoutBytes, err := os.ReadFile(catalogPath)
	if err != nil {
		t.Fatal(err)
	}
	var published domain.Catalog
	if err := json.Unmarshal(layoutBytes, &published); err != nil || bytes.Contains(layoutBytes, []byte(`"restoreProfiles"`)) {
		t.Fatalf("legacy catalog format changed: %+v, %v", published.Profiles, err)
	}
	var sharedDocument catalogProfilesDocument
	sharedBytes, err := os.ReadFile(filepath.Join(legacyClone, catalogProfilesFile))
	if err != nil || json.Unmarshal(sharedBytes, &sharedDocument) != nil ||
		len(sharedDocument.Profiles) != 1 || sharedDocument.Profiles[0].ID != id {
		t.Fatalf("shared profile sidecar: %+v, %v", sharedDocument, err)
	}
	published.Workspaces[0].Name = "Edited by an older client"
	layoutBytes, _ = domain.Encode(published)
	if err := os.WriteFile(catalogPath, layoutBytes, 0600); err != nil {
		t.Fatal(err)
	}
	gitFixture(t, legacyClone, "add", "catalog.json")
	gitFixture(t, legacyClone, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "-m", "Edit layout with legacy client")
	gitFixture(t, legacyClone, "push", "origin", "main")

	receiver, receiverRoot := syncDevice(t, f)
	connectSync(t, receiver)
	profileSync(t, receiver, "sync.download", map[string]any{"migrateCatalog": true})
	receiverSecond := t.TempDir()
	for ws, local := range map[string]string{firstWS: receiverRoot, secondWS: receiverSecond} {
		if _, err := receiver.Execute(ctx, change("workspace.attach", ws, map[string]any{"root": local})); err != nil {
			t.Fatal(err)
		}
	}
	empty, err := receiver.ReviewRestoreProfile(ctx, id)
	if err != nil || len(empty.Rows) != 2 || slices.ContainsFunc(empty.Rows, func(row RestoreProfileRow) bool { return row.Action != "clone" }) {
		t.Fatalf("empty roots: %+v, %v", empty, err)
	}
	if err := os.Mkdir(filepath.Join(receiverRoot, "Work"), 0700); err != nil {
		t.Fatal(err)
	}
	existing := filepath.Join(receiverRoot, "Work", "project")
	gitFixture(t, receiverRoot, "clone", f.Project, existing)
	gitFixture(t, existing, "remote", "set-url", "origin", "https://github.com/developer/project.git")
	dirty := filepath.Join(existing, "draft.txt")
	if err := os.WriteFile(dirty, []byte("preserve me"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = receiver.RunRestoreProfile(ctx, id, empty.Review)
	requireCode(t, err, "JOB_REQUIRED")
	approved := context.WithValue(ctx, approvedJobContextKey{}, domain.ID("req"))
	_, err = receiver.RunRestoreProfile(approved, id, empty.Review)
	requireCode(t, err, "PLAN_STALE")

	var fetched syncatomic.Bool
	runGit := receiver.Git.Run
	receiver.Git.Run = func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
		for i, arg := range args {
			if arg == "https://github.com/original/project.git" {
				fetched.Store(true)
				args = slices.Clone(args)
				args[i] = upstreamRemote
				break
			}
		}
		return runGit(ctx, tool, dir, args...)
	}
	mixed, err := receiver.ReviewRestoreProfile(ctx, id)
	if err != nil || len(mixed.Rows) != 2 || !slices.ContainsFunc(mixed.Rows, func(row RestoreProfileRow) bool { return row.Action == "bind" }) ||
		!slices.ContainsFunc(mixed.Rows, func(row RestoreProfileRow) bool { return row.Action == "clone" }) {
		t.Fatalf("existing and empty roots: %+v, %v", mixed, err)
	}
	f.FailClone = true
	partial := profileJob(t, receiver, id, mixed.Review)
	if len(partial.Items) != 2 || !slices.ContainsFunc(partial.Items, func(row RestoreProfileItem) bool { return row.Action == "bind" && row.State == "succeeded" }) ||
		!slices.ContainsFunc(partial.Items, func(row RestoreProfileItem) bool { return row.Action == "clone" && row.State == "failed" }) {
		t.Fatalf("partial restore: %+v", partial)
	}
	failedIndex := slices.IndexFunc(partial.Items, func(item RestoreProfileItem) bool { return item.State == "failed" })
	cloneID := gitOperationID(partial.Items[failedIndex].PlanID)
	var failedClone GitBatch
	if err := receiver.locked(ctx, true, func(root *os.Root) error {
		var err error
		failedClone, err = receiver.readGitBatchFile(root, cloneID)
		if err != nil {
			return err
		}
		uncertain := domain.Clone(failedClone)
		uncertain.State, uncertain.Items[0].State = "interrupted", "interrupted"
		return receiver.saveGit(root, uncertain)
	}); err != nil {
		t.Fatal(err)
	}
	interrupted := domain.Clone(partial)
	interrupted.Items[failedIndex].State = "interrupted"
	if err := receiver.saveRestoreProfileRun(ctx, interrupted); err != nil {
		t.Fatal(err)
	}
	blocked, err := receiver.ReviewProfileOverview(ctx, id)
	if err != nil || !slices.ContainsFunc(blocked.Rows, func(row RestorePlacement) bool {
		return row.RepositoryID == secondID && row.State == "attention" &&
			row.Next.Kind == "review-recovery" && row.Next.OperationID == cloneID
	}) {
		t.Fatalf("interrupted clone must point to recovery: %+v, %v", blocked, err)
	}
	_, err = receiver.RunRestoreProfile(approved, id, blocked.Review)
	requireCode(t, err, "PLAN_BLOCKED")
	if err := receiver.locked(ctx, true, func(root *os.Root) error { return receiver.saveGit(root, failedClone) }); err != nil {
		t.Fatal(err)
	}
	if err := receiver.saveRestoreProfileRun(ctx, partial); err != nil {
		t.Fatal(err)
	}
	f.FailClone = false
	reopened, err := New(receiver.Directory, receiver.Validator)
	if err != nil {
		t.Fatal(err)
	}
	reopened.Git = receiver.Git
	receiver = reopened
	recorded, err := receiver.RestoreProfileRun(ctx, partial.JobID)
	if err != nil || domain.Hash(recorded) != domain.Hash(partial) {
		t.Fatalf("reopened restore evidence: %+v, %v", recorded, err)
	}
	remaining, err := receiver.ReviewRestoreProfile(ctx, id)
	if err != nil || !slices.ContainsFunc(remaining.Rows, func(row RestoreProfileRow) bool { return row.Action == "reuse" }) {
		t.Fatalf("resume review: %+v, %v", remaining, err)
	}
	resumed, err := receiver.ReviewProfileOverview(ctx, id)
	if err != nil || resumed.Review != remaining.Review || len(resumed.Rows) != 2 ||
		!slices.ContainsFunc(resumed.Rows, func(row RestorePlacement) bool {
			return row.RepositoryID == first && row.State == "connected" && row.Previous != nil && row.Previous.State == "complete"
		}) || !slices.ContainsFunc(resumed.Rows, func(row RestorePlacement) bool {
		return row.RepositoryID == secondID && row.State == "clone" && row.Previous != nil && row.Previous.State == "remaining"
	}) {
		t.Fatalf("resume overview lost the completed and remaining placements: %+v, %v", resumed, err)
	}
	if err := receiver.Validator.CheckTyped("restore-overview", resumed, nil); err != nil {
		t.Fatal(err)
	}
	finished := profileJob(t, receiver, id, remaining.Review)
	if !fetched.Load() || slices.ContainsFunc(finished.Items, func(item RestoreProfileItem) bool { return item.State != "reused" && item.State != "succeeded" }) {
		t.Fatalf("resumed restore: %+v, upstream fetched: %v", finished, fetched.Load())
	}
	if content, err := os.ReadFile(dirty); err != nil || string(content) != "preserve me" {
		t.Fatalf("existing changes were not preserved: %q, %v", content, err)
	}
	checkout := filepath.Join(receiverSecond, "fixture")
	if gitFixture(t, checkout, "rev-parse", "HEAD") != next[0].Commit ||
		gitFixture(t, checkout, "remote", "get-url", "origin") != "https://github.com/developer/project.git" {
		t.Fatal("upstream restoration did not preserve the pinned commit and fork origin")
	}

	freshDevice, freshRoot := syncDevice(t, f)
	freshDevice.Git = receiver.Git
	connectSync(t, freshDevice)
	profileSync(t, freshDevice, "sync.download", map[string]any{"migrateCatalog": true})
	freshSecond := t.TempDir()
	for ws, local := range map[string]string{firstWS: freshRoot, secondWS: freshSecond} {
		if _, err := freshDevice.Execute(ctx, change("workspace.attach", ws, map[string]any{"root": local})); err != nil {
			t.Fatal(err)
		}
	}
	blank, err := freshDevice.ReviewRestoreProfile(ctx, id)
	if err != nil || slices.ContainsFunc(blank.Rows, func(row RestoreProfileRow) bool { return row.Action != "clone" }) {
		t.Fatalf("empty device review: %+v, %v", blank, err)
	}
	all := profileJob(t, freshDevice, id, blank.Review)
	if len(all.Items) != 2 || slices.ContainsFunc(all.Items, func(item RestoreProfileItem) bool { return item.State != "succeeded" }) {
		t.Fatalf("empty device restore: %+v", all)
	}
	if got := gitFixture(t, filepath.Join(freshRoot, "Work", "project"), "rev-parse", "HEAD"); got != pins[0].Commit {
		t.Fatalf("empty device HEAD %s differs from the pin %s", got, pins[0].Commit)
	}
	earlier, err = source.EditRestoreProfile(ctx, id, "", old, "", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	rolledBack, err := source.EditRestoreProfile(ctx, id, "", old, earlier.Review, nil, false)
	if err != nil || !rolledBack.Applied || len(rolledBack.Profile.Revisions) != 3 ||
		!slices.Equal(rolledBack.Profile.Current().Entries, pins) {
		t.Fatalf("reviewed rollback did not preserve history: %+v, %v", rolledBack, err)
	}
}

func TestRestoreProfileReportsUncertainPlacementAfterWorkerStops(t *testing.T) {
	ctx := t.Context()
	s, _ := fixtureStore(t)
	jobID, profileID := domain.ID("req"), domain.ID("prf")
	intent, _ := json.Marshal(map[string]any{"command": "profile.apply", "arguments": map[string]any{"profileId": profileID, "review": domain.Hash("preview")}})
	if _, err := s.SubmitApprovedJob(ctx, jobID, intent); err != nil {
		t.Fatal(err)
	}
	stopped := errors.New("worker stopped after starting this placement")
	_, err := s.RunApprovedJob(ctx, jobID, func(ctx context.Context, job ApprovedJob) (json.RawMessage, error) {
		run := RestoreProfileRun{Version: 1, JobID: job.ID, ProfileID: profileID, Revision: domain.Hash("profile"),
			Items: []RestoreProfileItem{{RestoreProfileRow: RestoreProfileRow{
				RestoreProfileEntry: domain.RestoreProfileEntry{PlacementID: domain.ID("repo"), SourceID: domain.ID("src"),
					Role: "origin", Commit: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}, Action: "clone"},
				State: "running", PlanID: domain.ID("plan")}}}
		if err := s.saveRestoreProfileRun(ctx, run); err != nil {
			return nil, err
		}
		return nil, stopped
	})
	if !errors.Is(err, stopped) {
		t.Fatalf("expected an interrupted job, got %v", err)
	}
	run, err := s.RestoreProfileRun(ctx, jobID)
	if err != nil || len(run.Items) != 1 || run.Items[0].State != "interrupted" || run.Items[0].PlanID == "" {
		t.Fatalf("lost uncertain placement evidence: %+v, %v", run, err)
	}
}

func profileSync(t *testing.T, s *Store, command string, args map[string]any) {
	t.Helper()
	ctx := t.Context()
	plan, err := s.SyncPrepare(ctx, change(command, "", args), true)
	if err != nil {
		t.Fatal(err)
	}
	approved := context.WithValue(ctx, approvedJobContextKey{}, domain.ID("req"))
	op, err := s.SyncApply(approved, plan, domain.ID("req"), domain.Hash(command))
	if err != nil || op.State != "succeeded" {
		t.Fatalf("profile sync %s: %s, %+v, %v", command, op.State, op.Error, err)
	}
}

func profileJob(t *testing.T, s *Store, profileID, review string) RestoreProfileRun {
	t.Helper()
	ctx, id := t.Context(), domain.ID("req")
	intent, _ := json.Marshal(map[string]any{"command": "profile.apply", "arguments": map[string]any{"profileId": profileID, "review": review}})
	if _, err := s.SubmitApprovedJob(ctx, id, intent); err != nil {
		t.Fatal(err)
	}
	_, err := s.RunApprovedJob(ctx, id, func(ctx context.Context, job ApprovedJob) (json.RawMessage, error) {
		run, err := s.RunRestoreProfile(ctx, profileID, review)
		if err != nil {
			return nil, err
		}
		return json.Marshal(map[string]any{"apiVersion": 1, "requestId": id, "ok": true, "status": "succeeded", "data": run, "errors": []any{}})
	})
	if err != nil {
		t.Fatal(err)
	}
	result, err := s.RestoreProfileRun(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return result
}
