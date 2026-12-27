package httpui

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"warigari/internal/adapters/gitclient"
	"warigari/internal/adapters/storage"
	"warigari/internal/application"
	"warigari/internal/domain"

	"github.com/gofrs/flock"
)

func TestHTTPCatalogSetupUploadAndPeriodicCheck(t *testing.T) {
	base := t.TempDir()
	remote := filepath.Join(base, "remote.git")
	cmd := exec.Command("git", "init", "--bare", "--template=", "--initial-branch=main", remote)
	if raw, e := cmd.CombinedOutput(); e != nil {
		t.Fatal(e, string(raw))
	}
	validator, e := domain.DefaultValidator()
	if e != nil {
		t.Fatal(e)
	}
	store, e := storage.New(filepath.Join(base, "data"), validator)
	if e != nil {
		t.Fatal(e)
	}
	creates := 0
	store.Git = &gitclient.Client{Run: func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
		joined := strings.Join(args, " ")
		if tool == "gh" {
			switch {
			case strings.HasPrefix(joined, "auth status"):
				return []byte(`{"hosts":{"github.com":[{"login":"developer","active":true,"state":"success","tokenSource":"keyring"}]}}`), nil
			case strings.HasPrefix(joined, "auth switch"):
				return nil, nil
			case strings.HasPrefix(joined, "repo view"):
				return []byte(`{"nameWithOwner":"developer/catalog","isPrivate":true,"viewerPermission":"ADMIN"}`), nil
			case strings.HasPrefix(joined, "api --method POST"):
				creates++
				if !strings.Contains(joined, "private=true") {
					t.Fatal("public creation request")
				}
				return []byte(`{"full_name":"developer/catalog","private":true}`), nil
			}
			t.Fatal("unexpected gh call", args)
		}
		copyArgs := append([]string{}, args...)
		for i, v := range copyArgs {
			if v == "https://github.com/developer/catalog.git" {
				copyArgs[i] = remote
			}
		}
		return gitclient.Execute(ctx, tool, dir, copyArgs...)
	}}
	server := fixture(t)
	server.app.Store = store
	cache, err := openSessionCache(filepath.Join(base, "ui-cache"))
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	server.sessionCache = cache
	cookie, csrf := login(t, server)
	call := func(id, command, mode string, args map[string]any) application.Result {
		t.Helper()
		body, _ := json.Marshal(application.Request{APIVersion: 1, RequestID: id, Command: command, Mode: mode, Arguments: args})
		response := request(server, "POST", "/api/v1/commands", string(body), testOrigin, cookie, csrf)
		var result application.Result
		if json.Unmarshal(response.Body.Bytes(), &result) != nil {
			t.Fatal(response.Body.String())
		}
		if !result.OK {
			t.Fatal(command, result.Errors)
		}
		if e := validator.CheckTyped("result", result, nil); e != nil {
			t.Fatal(e)
		}
		return result
	}
	call(domain.ID("req"), "auth.select", "execute", map[string]any{"account": "developer"})
	args := map[string]any{"owner": "developer", "name": "catalog"}
	preview := call(domain.ID("req"), "sync.create", "plan", args)
	if preview.Status != "planned" {
		t.Fatal(preview)
	}
	requestID := domain.ID("req")
	created := call(requestID, "sync.create", "execute", args)
	call(requestID, "sync.create", "execute", args)
	if creates != 1 {
		t.Fatal("remote creation replayed")
	}
	if e = validator.CheckTyped("sync-operation", created.Data, nil); e != nil {
		t.Fatal(e)
	}
	planned := call(domain.ID("req"), "sync.upload", "plan", map[string]any{})
	planID := planned.Data.(map[string]any)["plan"].(map[string]any)["id"].(string)
	uploaded := call(domain.ID("req"), "plan.apply", "execute", map[string]any{"planId": planID})
	if e = validator.CheckTyped("sync-operation", uploaded.Data, nil); e != nil {
		t.Fatal(e)
	}
	history := request(server, "GET", "/api/v1/sync-history", "", testOrigin, cookie, "")
	var transfers struct {
		OK   bool
		Data []map[string]any
	}
	if err := json.Unmarshal(history.Body.Bytes(), &transfers); err != nil || history.Code != 200 || !transfers.OK || len(transfers.Data) != 2 {
		t.Fatalf("unexpected transfer history: %s, %v", history.Body.String(), err)
	}
	uploadedData := uploaded.Data.(map[string]any)
	recovery := call(domain.ID("req"), "sync.recovery", "execute", map[string]any{"operationId": uploadedData["id"]})
	if err := validator.CheckTyped("sync-recovery", recovery.Data, nil); err != nil {
		t.Fatal(err)
	}
	recoveryData := recovery.Data.(map[string]any)["recovery"].(map[string]any)
	if recoveryData["phase"] != "local-accepted" || recoveryData["nextAction"] != "none" {
		t.Fatalf("unexpected recovery state: %+v", recoveryData)
	}
	match := false
	for _, row := range transfers.Data {
		if _, hasPlan := row["plan"]; hasPlan {
			t.Fatal("transfer history included a full sync plan")
		}
		if row["id"] == uploadedData["id"] {
			match = row["command"] == "sync.upload" && row["trigger"] == "manual" && row["metadataAccepted"] == true &&
				row["commit"] == uploadedData["commit"] && row["finishedAt"] == uploadedData["finishedAt"]
		}
	}
	if !match {
		t.Fatalf("the transfer summary lost the completed upload details: %+v", transfers.Data)
	}
	status := call(domain.ID("req"), "sync.status", "execute", map[string]any{})
	if status.Data.(map[string]any)["connected"] != true {
		t.Fatal(status)
	}
	raw, e := os.ReadFile(filepath.Join(base, "data", "state.json"))
	if e != nil || !strings.Contains(string(raw), "syncBase") {
		t.Fatal("baseline was not persisted", e)
	}

	// With an accepted head, each check makes just one branch observation.
	observations := make(chan struct{}, 2)
	run := store.Git.Run
	store.Git.Run = func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
		if tool == "git" && slices.Contains(args, "ls-remote") {
			select {
			case observations <- struct{}{}:
			default:
			}
		}
		return run(ctx, tool, dir, args...)
	}
	server.app.AutoSyncEnabled = true
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	stopped := make(chan struct{})
	go func() {
		defer close(stopped)
		server.runAutoSync(ctx, 100*time.Millisecond, io.Discard)
	}()
	defer func() {
		cancel()
		<-stopped
	}()
	for range 2 {
		select {
		case <-observations:
		case <-ctx.Done():
			t.Fatal("the worker did not check again")
		}
	}
	var activity autoSyncActivity
	for {
		activity = server.autoSyncStatus()
		if len(activity.Checks) >= 2 {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("two completed checks did not appear in history")
		case <-time.After(5 * time.Millisecond):
		}
	}
	first, second := activity.Checks[1], activity.Checks[0]
	if activity.NextCheckAt == nil || !first.StartedAt.Before(second.StartedAt) ||
		first.FinishedAt.Before(first.StartedAt) || second.FinishedAt.Before(second.StartedAt) ||
		first.State != "current" || second.State != "current" || first.Commit == "" || first.Commit != second.Commit ||
		first.Source != "startup" || second.Source != "interval" ||
		first.InstanceID != activity.InstanceID || second.InstanceID != activity.InstanceID {
		t.Fatalf("unexpected activity: %+v", activity)
	}
	cancel()
	<-stopped
	saved, err := server.app.ReadCheckHistory(t.Context())
	if err != nil || len(saved.Catalog) < 2 || !slices.ContainsFunc(saved.Catalog, func(check storage.CheckRecord) bool {
		return check.StartedAt.Equal(first.StartedAt) && check.Commit == first.Commit && check.InstanceID == first.InstanceID
	}) {
		t.Fatalf("completed check was not saved: %+v, %v", saved, err)
	}
	status = call(domain.ID("req"), "sync.status", "execute", map[string]any{})
	if status.Data.(map[string]any)["automaticSync"] != true {
		t.Fatal(status)
	}

	lease := flock.New(filepath.Join(store.Directory, "sync-cache", ".lock"))
	if locked, err := lease.TryLock(); err != nil || !locked {
		t.Fatalf("own catalog cache for manual work: %t, %v", locked, err)
	}
	t.Cleanup(func() { _ = lease.Close() })
	historyAfterLock, retry := server.checkCatalog(t.Context(), io.Discard, saved.Catalog, "manual", time.Now().Add(autoSyncInterval), false)
	if retry.IsZero() || len(historyAfterLock) == 0 || historyAfterLock[0].State != "waiting" || historyAfterLock[0].ErrorCode != "STATE_LOCKED" {
		t.Fatalf("cache contention should defer the check: %+v, retry %v", historyAfterLock, retry)
	}
	view := server.catalogView(t.Context(), server.autoSyncStatus(), true)
	if view.LastSuccess == nil || view.LastAttempt == nil || view.LastAttempt.State != "waiting" ||
		view.NextRegularAt == nil || view.NextRetryAt == nil || !view.NextRetryAt.Before(*view.NextRegularAt) {
		t.Fatalf("lost the last success or the regular deadline: %+v", view)
	}
	historyAfterRetry, _ := server.checkCatalog(t.Context(), io.Discard, historyAfterLock, "retry", *view.NextRegularAt, false)
	if historyAfterRetry[0].Trigger != "retry" || historyAfterRetry[0].Source != "interval" || historyAfterRetry[0].Connection != view.Connection {
		t.Fatalf("retry classification lost: %+v", historyAfterRetry[0])
	}
	legacyHistory := server.app.CheckHistory(t.Context(), domain.ID("req")).Data.(storage.CheckHistory)
	if legacyHistory.Catalog[0].Trigger != "" || legacyHistory.Catalog[0].Connection != "" ||
		legacyHistory.Catalog[0].Source != "interval" {
		t.Fatal("extended fields escaped into ui.check-history v1")
	}
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}
	call(domain.ID("req"), "workspace.create", "execute", map[string]any{"name": "Local workspace", "root": t.TempDir()})
	autoUpload, err := store.CatalogAutoUpload(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	autoUpload, err = store.SetCatalogAutoUpload(t.Context(), autoUpload.Connection, true)
	if err != nil || autoUpload.Revision == "" {
		t.Fatalf("expected a dirty automatic upload: %+v, %v", autoUpload, err)
	}
	store.Fault = func(point string) error {
		if point == "after-sync-push" {
			return errors.New("lost reply")
		}
		return nil
	}
	outcome, err := store.AutoUpload(t.Context(), autoUpload.Revision)
	if err == nil || outcome.OperationID == "" {
		t.Fatalf("expected interrupted automatic upload, got %+v, %v", outcome, err)
	}
	store.Fault = nil
	_, retry = server.checkCatalog(t.Context(), io.Discard, historyAfterLock, "manual", time.Now().Add(autoSyncInterval), false)
	blocked := server.autoSyncStatus()
	if !retry.IsZero() || blocked.State != "blocked" || blocked.OperationID != outcome.OperationID || blocked.Recovery == nil || blocked.Recovery.Phase != "remote-unconfirmed" || blocked.Recovery.NextAction != "verify-and-resume" {
		t.Fatalf("the worker lost interrupted upload evidence: %+v, retry %v", blocked, retry)
	}
}
