package httpui

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"warigari/internal/adapters/storage"
	"warigari/internal/application"
	"warigari/internal/domain"
)

func TestControlEndpointsRequireTokenAndMintFreshLaunchURL(t *testing.T) {
	s := fixture(t)
	s.controlToken = secret()
	stopped := make(chan struct{})
	s.stopFunc = func() { close(stopped) }

	// Browser/unauthenticated requests must be rejected.
	if request(s, "GET", "/api/v1/control/status", "", "", nil, "").Code != 403 {
		t.Fatal("control status accepted without control token")
	}
	if request(s, "GET", catalogStatusEndpoint, "", "", nil, "").Code != 403 {
		t.Fatal("automatic catalog status accepted without control token")
	}
	if request(s, "POST", "/api/v1/control/launch", "", testOrigin, nil, "").Code != 403 {
		t.Fatal("control launch accepted without control token")
	}

	// Authenticate with the local control token.
	call := func(method, endpoint string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, testOrigin+endpoint, nil)
		r.Header.Set("X-Warigari-Control", s.controlToken)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		return w
	}

	statusResp := call(http.MethodGet, "/api/v1/control/status")
	if statusResp.Code != 200 || !strings.Contains(statusResp.Body.String(), `"running":true`) {
		t.Fatalf("control status failed: %d %s", statusResp.Code, statusResp.Body)
	}
	statusResp = call(http.MethodGet, catalogStatusEndpoint)
	status, err := decodeControlResponse[CatalogAutomationStatus](statusResp.Body)
	if statusResp.Code != 200 || err != nil || status.Availability != "live" || status.Download.State != "disabled" || status.InstanceID != s.instance {
		t.Fatalf("automatic catalog status failed: %d %+v %v", statusResp.Code, status, err)
	}
	if resp := call(http.MethodPost, catalogStatusEndpoint); resp.Code != 405 {
		t.Fatalf("automatic status unexpectedly accepts a mutation: %d", resp.Code)
	}

	// Consume the initial bootstrap token first, then mint a fresh one via control/launch.
	_, _ = login(t, s)
	launchResp := call(http.MethodPost, "/api/v1/control/launch")
	if launchResp.Code != 200 {
		t.Fatalf("control launch failed: %d %s", launchResp.Code, launchResp.Body)
	}
	var payload struct {
		Data LaunchHandoff `json:"data"`
	}
	if err := json.Unmarshal(launchResp.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode launch handoff: %v", err)
	}
	if !payload.Data.validFor(testOrigin) {
		t.Fatal("rejected server-issued launch handoff")
	}
	prefix := testOrigin + "/#bootstrap="
	if !strings.HasPrefix(payload.Data.LaunchURL, prefix) {
		t.Fatalf("unexpected launch URL: %q", payload.Data.LaunchURL)
	}
	freshToken := strings.TrimPrefix(payload.Data.LaunchURL, prefix)
	bootstrapResp := request(s, "POST", "/api/v1/session/bootstrap", `{"token":"`+freshToken+`"}`, testOrigin, nil, "")
	if bootstrapResp.Code != 200 {
		t.Fatalf("fresh launch token was rejected: %d %s", bootstrapResp.Code, bootstrapResp.Body)
	}

	stopResp := call(http.MethodPost, "/api/v1/control/stop")
	if stopResp.Code != 200 {
		t.Fatalf("control stop failed: %d %s", stopResp.Code, stopResp.Body)
	}
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("control stop did not invoke the stop callback")
	}
}

func TestManualAutoSyncTriggerEndpoint(t *testing.T) {
	s := fixture(t)
	cookie, csrf := login(t, s)

	// Disabled auto-sync rejects manual trigger.
	if resp := request(s, "POST", "/api/v1/auto-sync/check", "", testOrigin, cookie, csrf); resp.Code != 409 {
		t.Fatalf("expected 409 when auto-sync disabled, got %d %s", resp.Code, resp.Body)
	}

	s.app.AutoSyncEnabled = true
	if resp := request(s, "POST", "/api/v1/auto-sync/check", "", testOrigin, cookie, csrf); resp.Code != 200 {
		t.Fatalf("expected 200 when auto-sync enabled, got %d %s", resp.Code, resp.Body)
	}
	select {
	case <-s.autoSyncTrigger:
	default:
		t.Fatal("auto-sync trigger channel was not signaled")
	}
}

func TestControlDestinations(t *testing.T) {
	if !validControlOrigin(testOrigin) {
		t.Fatal("expected the local UI origin")
	}
	for _, origin := range []string{"https://example.invalid:443", "http://localhost:12345", testOrigin + "/", testOrigin + "?q=1", "http://127.0.0.1:0", "http://127.0.0.1:65536"} {
		if validControlOrigin(origin) {
			t.Errorf("accepted invalid control origin %q", origin)
		}
	}
	client := controlClient()
	if client.CheckRedirect == nil || client.CheckRedirect(nil, nil) != http.ErrUseLastResponse {
		t.Fatal("the control client must stop at the original response")
	}
}

func TestLaunchHandoffRequiresRegisteredOriginAndBootstrapForm(t *testing.T) {
	token := secret()
	for _, handoff := range []LaunchHandoff{
		{URL: "http://127.0.0.1:23456", LaunchURL: testOrigin + "/#bootstrap=" + token},
		{URL: testOrigin, LaunchURL: "http://127.0.0.1:23456/#bootstrap=" + token},
		{URL: testOrigin, LaunchURL: "https://example.invalid/"},
		{URL: testOrigin, LaunchURL: testOrigin + "/other#bootstrap=" + token},
		{URL: testOrigin, LaunchURL: testOrigin + "/#bootstrap=invalid"},
	} {
		if handoff.validFor(testOrigin) {
			t.Fatal("accepted an invalid launch handoff")
		}
	}
}

func TestControlResponseBounds(t *testing.T) {
	const envelope = `{"ok":true,"data":{"running":true}}`
	atLimit := envelope + strings.Repeat(" ", maxControlResponseBytes-len(envelope))
	status, err := decodeControlResponse[InstanceStatus](strings.NewReader(atLimit))
	if err != nil || !status.Running {
		t.Fatalf("valid bounded status: %+v, %v", status, err)
	}
	for _, invalid := range []string{atLimit + " ", envelope + envelope} {
		if _, err := decodeControlResponse[InstanceStatus](strings.NewReader(invalid)); err == nil {
			t.Error("accepted an oversized or trailing response")
		}
	}
}

func isolatedControlProfile(t *testing.T) (*application.Service, *os.Root) {
	t.Helper()
	base := t.TempDir()
	app := application.New()
	app.CacheDir = func() (string, error) { return base, nil }
	app.Env = func(key string) string {
		if key == "WARIGARI_DATA_DIR" {
			return filepath.Join(base, "data")
		}
		return os.Getenv(key)
	}
	dir, err := app.UISessionCache()
	if err != nil {
		t.Fatal(err)
	}
	cache, err := openSessionCache(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cache.Close() })
	return app, cache
}

func TestAutomaticCatalogStatusFallbackKeepsHistoryWithoutSchedule(t *testing.T) {
	app, cache := isolatedControlProfile(t)
	now := time.Now().UTC()
	check := storage.CheckRecord{StartedAt: now, FinishedAt: now, Source: "startup", State: "current", InstanceID: "prior-instance"}
	if _, err := app.AppendCheck(t.Context(), "catalog", check); err != nil {
		t.Fatal(err)
	}
	verify := func(want string) {
		t.Helper()
		status, err := QueryCatalogAutomation(t.Context(), app)
		if err != nil || status.Availability != want || status.InstanceID != "" || status.Download.State != "unavailable" ||
			status.Download.NextCheckAt != nil || status.Upload.NextAttemptAt != nil || status.Download.LastCheck == nil || status.Download.LastCheck.InstanceID != check.InstanceID {
			t.Fatalf("expected %s status with saved evidence: %+v, %v", want, status, err)
		}
		validator, err := domain.DefaultValidator()
		if err != nil {
			t.Fatal(err)
		}
		if err := validator.CheckTyped("sync-automatic-status", status, nil); err != nil {
			t.Fatal(err)
		}
	}
	verify("offline")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/control/status" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, `{"ok":true,"data":{"running":true}}`)
	}))
	defer srv.Close()
	if err := saveInstance(cache, UIInstance{Origin: srv.URL, ControlToken: secret()}); err != nil {
		t.Fatal(err)
	}
	verify("unsupported")
	srv.Close()
	verify("offline")
}

func TestControlFailurePreservesInstanceAndAllowsRetry(t *testing.T) {
	app, cache := isolatedControlProfile(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/v1/control/status" {
			_, _ = io.WriteString(w, `{"ok":true,"data":{"running":true}}`)
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()
	info := UIInstance{Origin: srv.URL, ControlToken: secret(), PID: os.Getpid(), Version: "test"}
	if err := saveInstance(cache, info); err != nil {
		t.Fatal(err)
	}
	if err := savePreferredPort(cache, srv.Listener.Addr().(*net.TCPAddr).Port); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := QueryInstance(ctx, app); !errors.Is(err, context.Canceled) {
		t.Fatalf("status lost cancellation: %v", err)
	}
	if stopped, err := RequestStop(t.Context(), app); err == nil || stopped {
		t.Fatalf("stop reported %t, %v", stopped, err)
	}
	ctx, cancel = context.WithCancel(t.Context())
	defer cancel()
	ready := false
	err := Run(ctx, app, 0, true, true, false, func(Ready) { ready = true; cancel() }, io.Discard)
	if ready || err == nil {
		t.Fatalf("ambiguous handoff started another UI: ready=%t err=%v", ready, err)
	}
	if status, err := QueryInstance(t.Context(), app); err != nil || !status.Running {
		t.Fatalf("lost registration after failed stop: %+v %v", status, err)
	}
	srv.Close()
	if status, err := QueryInstance(t.Context(), app); err != nil || status.Running {
		t.Fatalf("closed listener: %+v %v", status, err)
	}
}

func TestUIReadinessRequiresInstanceRegistration(t *testing.T) {
	app, cache := isolatedControlProfile(t)
	if err := cache.Mkdir(instanceFile, 0700); err != nil {
		t.Fatal(err)
	}
	run := func() (bool, error) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		ready := false
		err := Run(ctx, app, 0, true, true, false, func(Ready) { ready = true; cancel() }, io.Discard)
		return ready, err
	}
	if ready, err := run(); ready || err == nil || !strings.Contains(err.Error(), "register the local UI instance") {
		t.Fatalf("unregistered UI reported ready=%t, err=%v", ready, err)
	}
	if err := cache.Remove(instanceFile); err != nil {
		t.Fatal(err)
	}
	if ready, err := run(); !ready || err != nil {
		t.Fatalf("retry after repairing registration: ready=%t err=%v", ready, err)
	}
}

func TestHandoffKeepsManualLaunchFileWhenBrowserIsUnavailable(t *testing.T) {
	app, cache := isolatedControlProfile(t)
	token := secret()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := "http://" + r.Host
		_ = json.NewEncoder(w).Encode(application.Success(application.ID("req"), LaunchHandoff{URL: origin, LaunchURL: origin + "/#bootstrap=" + token, Version: "test"}))
	}))
	defer srv.Close()
	if err := saveInstance(cache, UIInstance{Origin: srv.URL, ControlToken: secret()}); err != nil {
		t.Fatal(err)
	}
	if err := savePreferredPort(cache, srv.Listener.Addr().(*net.TCPAddr).Port); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", t.TempDir())
	var ready Ready
	var diagnostics strings.Builder
	err := Run(t.Context(), app, 0, true, false, false, func(r Ready) { ready = r }, &diagnostics)
	if err != nil || ready.LaunchFile == "" {
		t.Fatalf("handoff failed: %v", err)
	}
	if filepath.Dir(ready.LaunchFile) != cache.Name() {
		t.Fatal("handoff file must remain in the private profile cache")
	}
	raw, err := os.ReadFile(ready.LaunchFile)
	if err != nil || !strings.Contains(string(raw), srv.URL+"/#bootstrap="+token) || !strings.Contains(diagnostics.String(), "private launch file") {
		t.Fatalf("manual launch fallback unavailable: %v", err)
	}
}

func TestBrowserLauncherOnlyReceivesPrivateFileURL(t *testing.T) {
	cache, err := openSessionCache(filepath.Join(t.TempDir(), "start here #1"))
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	token := secret()
	launchFile, err := writeLaunchFile(cache, testOrigin+"/#bootstrap="+token)
	if err != nil {
		t.Fatal(err)
	}
	cmd, err := launchBrowserCommand(t.Context(), launchFile)
	if err != nil {
		t.Fatal(err)
	}
	for _, arg := range cmd.Args {
		if strings.Contains(arg, token) || strings.Contains(arg, "#bootstrap=") {
			t.Fatal("browser launcher received a session credential")
		}
	}
	target, err := url.Parse(cmd.Args[len(cmd.Args)-1])
	if err != nil || target.Scheme != "file" || target.Fragment != "" || target.RawQuery != "" ||
		!strings.HasSuffix(target.Path, "/start here #1/open.html") {
		t.Fatal("browser launcher did not receive the escaped private file URL")
	}
	page, err := os.ReadFile(launchFile)
	if err != nil || !strings.Contains(string(page), token) {
		t.Fatal("private launch file did not receive the session token")
	}
}
