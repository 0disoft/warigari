package storage

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"warigari/internal/domain"
)

func TestLocalCatalogMigrationPreservesCheckoutAndBacksUpLegacyBytes(t *testing.T) {
	ctx := t.Context()
	s, root, workspace := registeredFixture(t)
	dir := filepath.Join(root, "project")
	initRepository(t, dir)
	if _, err := s.Execute(ctx, change("repo.add", workspace, map[string]any{"relativePath": "project", "categoryId": nil})); err != nil {
		t.Fatal(err)
	}
	dirtyPath := filepath.Join(dir, "local.txt")
	if err := os.WriteFile(dirtyPath, []byte("uncommitted"), 0600); err != nil {
		t.Fatal(err)
	}
	before, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	w, local := before.Snapshot.Find(workspace)
	id := w.Repositories[0].ID
	review, err := s.MigrateLocalCatalog(ctx, "")
	if err != nil || review.Applied || review.Placements != 1 {
		t.Fatalf("migration preview: %+v, %v", review, err)
	}
	_, err = s.MigrateLocalCatalog(ctx, domain.Hash("unrelated review"))
	requireCode(t, err, "PLAN_STALE")
	applied, err := s.MigrateLocalCatalog(ctx, review.Review)
	if err != nil || !applied.Applied {
		t.Fatalf("migration: %+v, %v", applied, err)
	}
	reopened, err := New(s.Directory, s.Validator)
	if err != nil {
		t.Fatal(err)
	}
	after, err := reopened.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	w, migrated := after.Snapshot.Find(workspace)
	if after.Snapshot.Catalog.Version != 2 || w.Repositories[0].ID != id || w.Repositories[0].Source == nil ||
		domain.Hash(*binding(local, id)) != domain.Hash(*binding(migrated, id)) {
		t.Fatalf("placement changed during migration: %+v", after.Snapshot)
	}
	if contents, err := os.ReadFile(dirtyPath); err != nil || string(contents) != "uncommitted" {
		t.Fatalf("dirty file changed: %q, %v", contents, err)
	}
	backup, err := os.ReadFile(filepath.Join(s.Directory, filepath.FromSlash(snapshotName(*before.Digest))))
	if err != nil || domain.Digest(backup) != *before.Digest {
		t.Fatalf("missing exact rollback snapshot: %v", err)
	}
}

func TestSyncCatalogMigrationUsesExplicitApprovalOnBothDevices(t *testing.T) {
	ctx := t.Context()
	f := syncRemotes(t)
	source, root := syncDevice(t, f)
	receiver, receiverRoot := syncDevice(t, f)
	workspace, _, id := sourceCatalog(t, source, root, f)
	connectSync(t, source)
	upload := syncChange(t, source, "sync.upload", map[string]any{})
	connectSync(t, receiver)
	syncChange(t, receiver, "sync.download", map[string]any{})
	plan, err := source.SyncPrepare(ctx, change("sync.upload", "", map[string]any{"migrateCatalog": true}), true)
	if err != nil || plan.Target.Version != 2 || plan.RemoteHead != upload.Commit {
		t.Fatalf("connected migration preview: %+v, %v", plan, err)
	}
	if got := gitFixture(t, f.Catalog, "rev-parse", "main"); got != upload.Commit {
		t.Fatalf("preview moved the remote: %s", got)
	}
	_, err = source.SyncApply(ctx, plan, domain.ID("req"), domain.Hash("unapproved catalog migration"))
	requireCode(t, err, "JOB_REQUIRED")
	approved := context.WithValue(ctx, approvedJobContextKey{}, domain.ID("req"))
	upgrade, err := source.SyncApply(approved, plan, domain.ID("req"), domain.Hash("approve catalog migration"))
	if err != nil || upgrade.State != "succeeded" {
		t.Fatalf("sync migration: %+v, %v", upgrade, err)
	}
	raw := gitFixture(t, f.Catalog, "show", "main:catalog.json")
	var committed domain.Catalog
	if err := json.Unmarshal([]byte(raw), &committed); err != nil || committed.Version != 2 {
		t.Fatalf("remote catalog: %s, %v", raw, err)
	}
	manifest, err := source.CaptureRestoreManifestWithTransport(ctx, workspace, []string{id}, "https")
	if err != nil || manifest.Version != 2 || len(manifest.Entries) != 1 ||
		manifest.Entries[0].PlacementID != id || manifest.Entries[0].RepositoryID != "" || manifest.Entries[0].SourceID == "" {
		t.Fatalf("migration pin: %+v, %v", manifest, err)
	}
	existing, err := source.ReviewPinnedRestore(ctx, workspace, manifest)
	if err != nil || len(existing) != 1 || existing[0].Action != "reuse" {
		t.Fatalf("existing checkout: %+v, %v", existing, err)
	}
	_, err = receiver.AutoDownload(ctx)
	requireCode(t, err, "SCHEMA_UNSUPPORTED")
	accept, err := receiver.SyncPrepare(ctx, change("sync.download", "", map[string]any{"migrateCatalog": true}), true)
	if err != nil {
		t.Fatal(err)
	}
	applied, err := receiver.SyncApply(approved, accept, domain.ID("req"), domain.Hash("adopt reviewed catalog format"))
	if err != nil || applied.State != "succeeded" {
		t.Fatalf("catalog adoption: %+v, %v", applied, err)
	}
	if _, err := receiver.Execute(ctx, change("workspace.attach", workspace, map[string]any{"root": receiverRoot})); err != nil {
		t.Fatal(err)
	}
	conflicting := manifest
	conflicting.Entries = append([]RestorePin(nil), manifest.Entries...)
	conflicting.Entries[0].SourceID = domain.ID("src")
	conflicts, err := receiver.ReviewPinnedRestore(ctx, workspace, conflicting)
	if err != nil || len(conflicts) != 1 || conflicts[0].Action != "identity-conflict" {
		t.Fatalf("unrelated source was accepted: %+v, %v", conflicts, err)
	}
	empty, err := receiver.ReviewPinnedRestore(ctx, workspace, manifest)
	if err != nil || len(empty) != 1 || empty[0].Action != "clone" {
		t.Fatalf("restore in empty folder: %+v, %v", empty, err)
	}
	pin := manifest.Entries[0]
	clone, err := receiver.GitPrepare(ctx, change("repo.clone", workspace, map[string]any{
		"repositoryIds": []string{id}, "checkoutRevision": pin.Revision, "expectedRemote": pin.Remote,
	}), true)
	if err != nil || clone.Plan.State != "ready" {
		t.Fatalf("restore preview: %+v, %v", clone, err)
	}
	_, err = receiver.GitApply(ctx, clone, domain.ID("req"), domain.Hash("unapproved clone"))
	requireCode(t, err, "JOB_REQUIRED")
	result, err := receiver.GitApply(approved, clone, domain.ID("req"), domain.Hash("restore a migrated placement"))
	if err != nil || len(result.Items) != 1 || result.Items[0].State != "succeeded" {
		t.Fatalf("restore from version 2: %+v, %v", result.Items, err)
	}
	if head := gitFixture(t, filepath.Join(receiverRoot, filepath.FromSlash(pin.Path)), "rev-parse", "HEAD"); head != pin.Revision {
		t.Fatalf("restored HEAD %s differs from pinned HEAD %s", head, pin.Revision)
	}
	next, err := receiver.SyncPrepare(ctx, change("sync.upload", "", map[string]any{}), true)
	if err != nil {
		t.Fatal(err)
	}
	uploaded, err := receiver.SyncApply(approved, next, domain.ID("req"), domain.Hash("upload a version 2 catalog"))
	if err != nil || uploaded.State != "succeeded" {
		t.Fatalf("catalog upload: %+v, %v", uploaded, err)
	}
}

func TestCatalogV2SourceChangeAndWorkspaceTransfer(t *testing.T) {
	ctx := t.Context()
	s, root, workspace := registeredFixture(t)
	for _, path := range []string{"primary", "secondary"} {
		dir := filepath.Join(root, path)
		initRepository(t, dir)
		gitFixture(t, dir, "remote", "add", "origin", "https://github.com/fixture/project.git")
		if _, err := s.Execute(ctx, change("repo.add", workspace, map[string]any{"relativePath": path, "categoryId": nil})); err != nil {
			t.Fatal(err)
		}
	}
	migration, err := s.MigrateLocalCatalog(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.MigrateLocalCatalog(ctx, migration.Review); err != nil {
		t.Fatal(err)
	}
	view, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	w, _ := view.Snapshot.Find(workspace)
	primary, secondary := w.Repositories[0].ID, w.Repositories[1].ID
	origin := &domain.ProjectRemote{Provider: "github", Project: "fixture/project"}
	upstream := &domain.ProjectRemote{Provider: "github", Project: "upstream/project"}
	source, err := s.ChangeCatalogSource(ctx, workspace, primary, "", origin, upstream, "")
	if err != nil || source.Applied {
		t.Fatalf("source preview: %+v, %v", source, err)
	}
	if _, err := s.ChangeCatalogSource(ctx, workspace, primary, "", origin, upstream, source.Review); err != nil {
		t.Fatal(err)
	}
	link, err := s.ChangeCatalogSource(ctx, workspace, secondary, primary, nil, nil, "")
	if err != nil || link.Source.ID != source.Source.ID {
		t.Fatalf("link preview: %+v, %v", link, err)
	}
	if _, err := s.ChangeCatalogSource(ctx, workspace, secondary, primary, nil, nil, link.Review); err != nil {
		t.Fatal(err)
	}
	portable, err := s.ExportWorkspace(ctx, workspace, "")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := domain.Encode(portable)
	if err != nil {
		t.Fatal(err)
	}
	receiver, err := New(filepath.Join(t.TempDir(), "data"), s.Validator)
	if err != nil {
		t.Fatal(err)
	}
	incoming, err := receiver.ImportWorkspace(ctx, raw, "")
	if err != nil || !incoming.Created || incoming.Repositories != 2 {
		t.Fatalf("transfer preview: %+v, %v", incoming, err)
	}
	if _, err := receiver.ImportWorkspace(ctx, raw, incoming.Review); err != nil {
		t.Fatal(err)
	}
	imported, err := receiver.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	w, _ = imported.Snapshot.Find(workspace)
	for _, repo := range w.Repositories {
		if repo.Source == nil || repo.Source.ID != source.Source.ID || repo.Source.Upstream == nil || *repo.Source.Upstream != *upstream {
			t.Fatalf("workspace transfer changed the shared source: %+v", repo)
		}
	}
	for _, relative := range []string{"primary", "secondary"} {
		if got := gitFixture(t, filepath.Join(root, relative), "remote", "get-url", "origin"); got != "https://github.com/fixture/project.git" {
			t.Fatalf("source review changed the existing origin of %s: %s", relative, got)
		}
	}
}

func TestAutomaticCatalogUploadUsesConsentOnVersionTwo(t *testing.T) {
	ctx := t.Context()
	fixture := syncRemotes(t)
	store, root := syncDevice(t, fixture)
	workspace, _, repo := sourceCatalog(t, store, root, fixture)
	connectSync(t, store)
	syncChange(t, store, "sync.upload", map[string]any{})
	plan, err := store.SyncPrepare(ctx, change("sync.upload", "", map[string]any{"migrateCatalog": true}), true)
	if err != nil {
		t.Fatal(err)
	}
	approved := context.WithValue(ctx, approvedJobContextKey{}, domain.ID("req"))
	upgrade, err := store.SyncApply(approved, plan, domain.ID("req"), domain.Hash("approve catalog migration"))
	if err != nil || upgrade.State != "succeeded" {
		t.Fatalf("sync migration: %+v, %v", upgrade, err)
	}
	setting, err := store.CatalogAutoUpload(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.SetCatalogAutoUpload(ctx, setting.Connection, true); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Execute(ctx, change("repo.edit", workspace, map[string]any{"repositoryId": repo, "description": "Version two automatic update"})); err != nil {
		t.Fatal(err)
	}
	execute := change("sync.upload", "", map[string]any{})
	review, err := store.SyncPrepare(ctx, execute, false)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.SyncApply(ctx, review, execute.RequestID, execute.RequestDigest)
	requireCode(t, err, "JOB_REQUIRED")
	setting, err = store.CatalogAutoUpload(ctx)
	if err != nil {
		t.Fatal(err)
	}
	result, err := store.AutoUpload(ctx, setting.Revision)
	if err != nil || result.State != "uploaded" || result.Commit == "" || fixture.Pushes != 3 {
		t.Fatalf("version two automatic upload: %+v, %v, %d pushes", result, err, fixture.Pushes)
	}
}

func TestV2OrphanRestoreKeepsSharedSource(t *testing.T) {
	ctx := context.WithValue(t.Context(), approvedJobContextKey{}, domain.ID("req"))
	remote := syncRemotes(t)
	a, root := syncDevice(t, remote)
	b, other := syncDevice(t, remote)
	ws, _, id := sourceCatalog(t, a, root, remote)
	migration, err := a.MigrateLocalCatalog(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.MigrateLocalCatalog(ctx, migration.Review); err != nil {
		t.Fatal(err)
	}
	origin := &domain.ProjectRemote{Provider: "github", Project: "developer/project"}
	upstream := &domain.ProjectRemote{Provider: "github", Project: "parent/project"}
	preview, err := a.ChangeCatalogSource(ctx, ws, id, "", origin, upstream, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.ChangeCatalogSource(ctx, ws, id, "", origin, upstream, preview.Review); err != nil {
		t.Fatal(err)
	}
	sync := func(s *Store, cmd string, args map[string]any) {
		t.Helper()
		plan, e := s.SyncPrepare(ctx, change(cmd, "", args), true)
		if e != nil || plan.State != "ready" {
			t.Fatalf("%s plan %s %v", cmd, plan.State, e)
		}
		op, e := s.SyncApply(ctx, plan, domain.ID("req"), domain.Hash(plan.ID))
		if e != nil || op.State != "succeeded" {
			t.Fatalf("%s %s %+v %v", cmd, op.State, op.Error, e)
		}
	}
	connectSync(t, a)
	sync(a, "sync.upload", map[string]any{})
	connectSync(t, b)
	sync(b, "sync.download", map[string]any{"migrateCatalog": true})
	if _, err = b.Execute(ctx, change("workspace.attach", ws, map[string]any{"root": other})); err != nil {
		t.Fatal(err)
	}
	if _, err = b.Execute(ctx, change("repo.remove", ws, map[string]any{"repositoryId": id, "removalPolicy": "keep-files"})); err != nil {
		t.Fatal(err)
	}
	sync(b, "sync.upload", map[string]any{})
	sync(a, "sync.download", map[string]any{})
	receipt, err := a.Execute(ctx, change("orphan.remove", ws, map[string]any{"entityId": id, "removalPolicy": "quarantine", "acknowledgeRisk": true}))
	if err != nil {
		t.Fatal(err)
	}
	reopened, err := New(a.Directory, a.Validator)
	if err != nil {
		t.Fatal(err)
	}
	reopened.Git = a.Git
	if _, err = reopened.Execute(ctx, change("trash.restore", ws, map[string]any{"operationId": receipt.OperationID, "entityId": id})); err != nil {
		t.Fatal(err)
	}
	view, err := reopened.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	w, _ := view.Snapshot.Find(ws)
	repo := editRepo(w, id)
	if repo == nil {
		t.Fatal("missing restored repository")
	}
	if raw, err := os.ReadFile(filepath.Join(root, "Work", "project", "local.txt")); err != nil || string(raw) != "A-only uncommitted" {
		t.Fatalf("local work changed: %q %v", raw, err)
	}
	if domain.Hash(repo.Source) != domain.Hash(preview.Source) {
		t.Fatalf("restored source %+v, want %+v", repo.Source, preview.Source)
	}
}
