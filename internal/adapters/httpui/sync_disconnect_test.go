package httpui

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"warigari/internal/adapters/gitclient"
	"warigari/internal/adapters/storage"
	"warigari/internal/application"
	"warigari/internal/domain"
)

func TestHTTPDisconnectCancelsCatalogUploadBeforePush(t *testing.T) {
	ctx, stop := context.WithTimeout(context.Background(), 15*time.Second)
	defer stop()
	base := t.TempDir()
	remote := filepath.Join(base, "catalog.git")
	if out, err := gitclient.Execute(ctx, "git", "", "init", "--bare", "--template=", "--initial-branch=main", remote); err != nil {
		t.Fatalf("initializing fixture Git repository: %v: %s", err, out)
	}
	validator, err := domain.DefaultValidator()
	if err != nil {
		t.Fatal(err)
	}
	store, err := storage.New(filepath.Join(base, "data"), validator)
	if err != nil {
		t.Fatal(err)
	}
	started := make(chan context.Context, 1)
	release := make(chan struct{})
	var blockNextRead atomic.Bool
	var pushes atomic.Int32
	store.Git = &gitclient.Client{Run: func(work context.Context, tool, dir string, args ...string) ([]byte, error) {
		if tool == "gh" {
			switch call := strings.Join(args, " "); {
			case strings.HasPrefix(call, "auth status"):
				return []byte(`{"hosts":{"github.com":[{"login":"developer","active":true,"state":"success","tokenSource":"keyring"}]}}`), nil
			case strings.HasPrefix(call, "auth switch"):
				return nil, nil
			case strings.HasPrefix(call, "repo view"):
				return []byte(`{"nameWithOwner":"developer/catalog","isPrivate":true,"viewerPermission":"ADMIN"}`), nil
			default:
				return nil, fmt.Errorf("unexpected gh command: %s", call)
			}
		}
		if slices.Contains(args, "ls-remote") && blockNextRead.CompareAndSwap(true, false) {
			started <- work
			select {
			case <-work.Done():
				return nil, work.Err()
			case <-release:
				return nil, errors.New("test ended before the transport was cancelled")
			}
		}
		if slices.Contains(args, "push") {
			pushes.Add(1)
		}
		localArgs := slices.Clone(args)
		for i, value := range localArgs {
			if value == "https://github.com/developer/catalog.git" {
				localArgs[i] = remote
			}
		}
		return gitclient.Execute(work, tool, dir, localArgs...)
	}}

	app := application.New()
	app.Store = store
	call := func(command, mode string, args map[string]any) application.Result {
		t.Helper()
		result := app.Dispatch(ctx, application.Request{APIVersion: 1, RequestID: domain.ID("req"), Command: command, Mode: mode, Arguments: args})
		if !result.OK {
			t.Fatalf("%s failed: %+v", command, result.Errors)
		}
		return result
	}
	call("auth.select", "execute", map[string]any{"account": "developer"})
	call("sync.connect", "execute", map[string]any{"repository": map[string]any{"host": "github.com", "owner": "developer", "name": "catalog"}})
	planned := call("sync.upload", "plan", map[string]any{})
	planID := planned.Data.(map[string]any)["plan"].(map[string]any)["id"].(string)
	stateFile := filepath.Join(store.Directory, "state.json")
	before, err := os.ReadFile(stateFile)
	if err != nil {
		t.Fatal(err)
	}

	network := httptest.NewUnstartedServer(nil)
	t.Cleanup(network.Close)
	t.Cleanup(func() { close(release) })
	origin := "http://" + network.Listener.Addr().String()
	s, err := New(origin, fixture(t).assets, app)
	if err != nil {
		t.Fatal(err)
	}
	bootstrap := httptest.NewRequest(http.MethodPost, origin+"/api/v1/session/bootstrap",
		strings.NewReader(fmt.Sprintf(`{"token":%q}`, s.bootstrap)))
	bootstrap.Header.Set("Origin", origin)
	bootstrap.Header.Set("Content-Type", "application/json")
	loginResponse := httptest.NewRecorder()
	s.ServeHTTP(loginResponse, bootstrap)
	var session struct {
		Data struct {
			CSRF string `json:"csrfToken"`
		} `json:"data"`
	}
	cookies := loginResponse.Result().Cookies()
	if err := json.Unmarshal(loginResponse.Body.Bytes(), &session); err != nil || loginResponse.Code != http.StatusOK || len(cookies) != 1 || session.Data.CSRF == "" {
		t.Fatalf("session setup failed: status %d, %v", loginResponse.Code, err)
	}

	handlerDone := make(chan struct{})
	network.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(handlerDone)
		s.ServeHTTP(w, r)
	})
	network.Start()
	requestCtx, disconnect := context.WithCancel(ctx)
	defer disconnect()
	requestID := domain.ID("req")
	body := fmt.Sprintf(`{"apiVersion":1,"requestId":%q,"command":"plan.apply","mode":"execute","arguments":{"planId":%q}}`, requestID, planID)
	req, err := http.NewRequestWithContext(requestCtx, http.MethodPost, origin+"/api/v1/commands", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Warigari-CSRF", session.Data.CSRF)
	req.AddCookie(cookies[0])
	blockNextRead.Store(true)
	requestDone := make(chan error, 1)
	go func() {
		response, err := network.Client().Do(req)
		if response != nil {
			response.Body.Close()
		}
		requestDone <- err
	}()
	var transport context.Context
	select {
	case transport = <-started:
	case err := <-requestDone:
		t.Fatalf("the command returned before the remote read started: %v", err)
	case <-ctx.Done():
		t.Fatal("the command never reached the remote read")
	}
	disconnect()
	select {
	case <-handlerDone:
	case <-ctx.Done():
		t.Fatal("the server kept waiting for Git after the HTTP client disconnected")
	}
	select {
	case err := <-requestDone:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("HTTP request did not end with cancellation: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("the HTTP client did not finish after cancellation")
	}
	if !errors.Is(transport.Err(), context.Canceled) {
		t.Fatalf("the transport did not receive cancellation: %v", transport.Err())
	}

	reopened, err := storage.New(store.Directory, validator)
	if err != nil {
		t.Fatal(err)
	}
	operations, err := reopened.SyncOperations(ctx, "", "list")
	if err != nil {
		t.Fatal(err)
	}
	cancelled := 0
	for _, op := range operations {
		if op.RequestID == requestID {
			cancelled++
			if op.State != "cancelled" || op.Accepted || op.Commit != "" || op.Finished == nil {
				t.Fatalf("the stopped upload was not recorded as cancelled: %+v", op)
			}
		}
	}
	if cancelled != 1 || pushes.Load() != 0 {
		t.Fatalf("expected one cancelled journal and no push, got %d journals and %d pushes", cancelled, pushes.Load())
	}
	after, err := os.ReadFile(stateFile)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("the stopped upload changed the accepted local snapshot: %v", err)
	}
}
