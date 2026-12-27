package httpui

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"
	"warigari"
	"warigari/internal/application"
)

const testOrigin = "http://127.0.0.1:12345"

func fixture(t *testing.T) *Server {
	t.Helper()
	assets := fstest.MapFS{"index.html": &fstest.MapFile{Data: []byte("<html>Warigari</html>")}, "build.json": &fstest.MapFile{Data: []byte(fmt.Sprintf(`{"version":%q}`, warigari.Version()))}}
	server, err := New(testOrigin, assets, application.New())
	if err != nil {
		t.Fatal(err)
	}
	return server
}

func request(s *Server, method, endpoint, body, origin string, cookie *http.Cookie, csrf string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, testOrigin+endpoint, strings.NewReader(body))
	if origin != "" {
		r.Header.Set("Origin", origin)
	}
	if body != "" {
		r.Header.Set("Content-Type", "application/json")
	}
	if cookie != nil {
		r.AddCookie(cookie)
	}
	if csrf != "" {
		r.Header.Set("X-Warigari-CSRF", csrf)
	}
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	return w
}

func login(t *testing.T, s *Server) (*http.Cookie, string) {
	t.Helper()
	response := request(s, "POST", "/api/v1/session/bootstrap", fmt.Sprintf(`{"token":%q}`, s.bootstrap), testOrigin, nil, "")
	if response.Code != 200 {
		t.Fatal("session bootstrap failed")
	}
	var value struct {
		Data struct {
			CSRF string `json:"csrfToken"`
		} `json:"data"`
	}
	if json.Unmarshal(response.Body.Bytes(), &value) != nil {
		t.Fatal("invalid bootstrap result")
	}
	return response.Result().Cookies()[0], value.Data.CSRF
}

func TestSessionOriginAndCSRFBoundary(t *testing.T) {
	t.Setenv("WARIGARI_DATA_DIR", filepath.Join(t.TempDir(), "data"))
	s := fixture(t)
	token := s.bootstrap
	if request(s, "GET", "/api/v1/version", "", "", nil, "").Code != 401 {
		t.Fatal("unauthenticated version is accessible")
	}
	for _, path := range []string{"/api/v1/auto-sync", "/api/v1/archive-update", "/api/v1/login-startup"} {
		if request(s, "GET", path, "", "", nil, "").Code != 401 {
			t.Fatalf("unauthenticated activity is accessible: %s", path)
		}
	}
	cookie, csrf := login(t, s)
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.Secure || cookie.Path != "/api/v1" {
		t.Fatal("unexpected loopback cookie policy")
	}
	if request(s, "GET", "/api/v1/version", "", "", cookie, "").Code != 200 {
		t.Fatal("session is not reusable on reload")
	}
	activity := request(s, "GET", "/api/v1/auto-sync", "", "", cookie, "")
	if activity.Code != 200 || !strings.Contains(activity.Body.String(), `"state":"disabled"`) {
		t.Fatal("authenticated automatic sync activity did not report the disabled state")
	}
	if strings.Contains(activity.Body.String(), `"revisions"`) {
		t.Fatal("the existing activity response changed without observation opt-in")
	}
	for _, tc := range []struct {
		cookie *http.Cookie
		status int
	}{{nil, 401}, {cookie, 200}} {
		r := httptest.NewRequest(http.MethodGet, testOrigin+"/api/v1/auto-sync", nil)
		r.Header.Set("X-Warigari-Observe", "1")
		if tc.cookie != nil {
			r.AddCookie(tc.cookie)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != tc.status || strings.Contains(w.Body.String(), `"revisions"`) != (tc.status == 200) {
			t.Fatalf("unexpected observation response: %d %s", w.Code, w.Body.String())
		}
	}
	if request(s, "POST", "/api/v1/session/bootstrap", fmt.Sprintf(`{"token":%q}`, token), testOrigin, nil, "").Code != 401 {
		t.Fatal("bootstrap token was replayed")
	}
	body := fmt.Sprintf(`{"apiVersion":1,"requestId":%q,"command":"doctor","mode":"execute","arguments":{}}`, application.ID("req"))
	if request(s, "POST", "/api/v1/commands", body, testOrigin, cookie, "").Code != 403 {
		t.Fatal("missing CSRF was accepted")
	}
	if request(s, "POST", "/api/v1/commands", body, "http://localhost:12345", cookie, csrf).Code != 403 {
		t.Fatal("another origin was accepted")
	}
	if request(s, "POST", "/api/v1/commands", body, "", cookie, csrf).Code != 403 {
		t.Fatal("missing origin was accepted")
	}
	if request(s, "POST", "/api/v1/commands", body, testOrigin, cookie, csrf).Code != 200 {
		t.Fatal("valid read-only command was rejected")
	}
	if request(s, "DELETE", "/api/v1/session", "", testOrigin, cookie, csrf).Code != 200 {
		t.Fatal("logout failed")
	}
	if request(s, "GET", "/api/v1/version", "", "", cookie, "").Code != 401 {
		t.Fatal("ended session is still usable")
	}
}

func TestOpenRepositoryFolderUsesTheVerifiedLocalBinding(t *testing.T) {
	s := fixture(t)
	base := t.TempDir()
	s.app.Env = func(key string) string {
		if key == "WARIGARI_DATA_DIR" {
			return filepath.Join(base, "data")
		}
		return os.Getenv(key)
	}
	root := filepath.Join(base, "workspace")
	folder := filepath.Join(root, "local project")
	if err := os.MkdirAll(folder, 0700); err != nil {
		t.Fatal(err)
	}
	git := exec.Command("git", "init", "--template=", folder)
	if output, err := git.CombinedOutput(); err != nil {
		t.Fatalf("initializing test repository: %v: %s", err, output)
	}
	ctx := context.Background()
	execute := func(name, workspaceID string, args map[string]any) {
		t.Helper()
		result := s.app.Dispatch(ctx, application.Request{
			APIVersion: 1, RequestID: application.ID("req"), Command: name,
			WorkspaceID: workspaceID, Mode: "execute", Arguments: args,
		})
		if !result.OK {
			t.Fatalf("%s failed: %v", name, result.Errors)
		}
	}
	execute("workspace.create", "", map[string]any{"name": "Development", "root": root})
	view, err := s.app.Store.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	workspaceID := view.Snapshot.Catalog.Workspaces[0].ID
	execute("repo.add", workspaceID, map[string]any{"relativePath": "local project", "categoryId": nil})
	view, err = s.app.Store.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	repositoryID := view.Snapshot.Catalog.Workspaces[0].Repositories[0].ID
	expected, err := filepath.EvalSymlinks(folder)
	if err != nil {
		t.Fatal(err)
	}
	calls, toolCalls := 0, 0
	s.openFolder = func(_ context.Context, path string) error {
		calls++
		if path != expected {
			t.Errorf("opened %q, want %q", path, expected)
		}
		return nil
	}
	s.openRepositoryTool = func(_ context.Context, tool, path string) error {
		toolCalls++
		if tool != "terminal" || path != expected {
			t.Errorf("opened %q at %q", tool, path)
		}
		return nil
	}
	const endpoint = "/api/v1/repository-folder"
	body := fmt.Sprintf(`{"workspaceId":%q,"repositoryId":%q}`, workspaceID, repositoryID)
	cookie, csrf := login(t, s)
	if response := request(s, "POST", endpoint, body, testOrigin, cookie, ""); response.Code != 403 {
		t.Fatalf("missing CSRF: %d", response.Code)
	}
	if response := request(s, "POST", endpoint, body, testOrigin, cookie, csrf); response.Code != 200 {
		t.Fatalf("opening the registered repository: %d %s", response.Code, response.Body)
	}
	stale := strings.TrimSuffix(body, "}") + `,"action":"prepared-terminal","review":"stale"}`
	if response := request(s, "POST", endpoint, stale, testOrigin, cookie, csrf); response.Code != 409 || toolCalls != 0 {
		t.Fatalf("unreviewed launch: %d %s", response.Code, response.Body)
	}
	terminal := strings.TrimSuffix(body, "}") + `,"action":"terminal"}`
	copyPath := strings.TrimSuffix(body, "}") + `,"action":"path"}`
	if response := request(s, "POST", endpoint, terminal, testOrigin, cookie, csrf); response.Code != 200 {
		t.Fatalf("opening a terminal: %d %s", response.Code, response.Body)
	}
	if response := request(s, "POST", endpoint, copyPath, testOrigin, cookie, csrf); response.Code != 200 ||
		!strings.Contains(response.Body.String(), fmt.Sprintf(`"path":%q`, expected)) {
		t.Fatalf("reading the verified path: %d %s", response.Code, response.Body)
	}
	if response := request(s, "POST", endpoint, strings.TrimSuffix(body, "}")+`,"action":"shell"}`, testOrigin, cookie, csrf); response.Code != 400 {
		t.Fatalf("unrecognized action: %d %s", response.Code, response.Body)
	}
	if err := os.Rename(folder, folder+" moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(folder, 0700); err != nil {
		t.Fatal(err)
	}
	if response := request(s, "POST", endpoint, body, testOrigin, cookie, csrf); response.Code != 409 {
		t.Fatalf("replaced repository folder: %d %s", response.Code, response.Body)
	}
	if response := request(s, "POST", endpoint, terminal, testOrigin, cookie, csrf); response.Code != 409 {
		t.Fatalf("terminal requested for a replaced directory: %d %s", response.Code, response.Body)
	}
	if calls != 1 || toolCalls != 1 {
		t.Fatalf("file manager called %d times and terminal %d times, want one each", calls, toolCalls)
	}
}

func TestPublicationPreviewFields(t *testing.T) {
	t.Setenv("WARIGARI_DATA_DIR", filepath.Join(t.TempDir(), "data"))
	s := fixture(t)
	cookie, csrf := login(t, s)
	for fields, want := range map[string]string{
		`"skipMetadata":true`: "PATH_INVALID",
		`"description":"Example","homepage":"https://example.org","topics":["cli"]`: "PATH_INVALID",
		`"SkipMetadata":true`:            "SCHEMA_INVALID",
		`"skipMetadata":true,"files":[]`: "SCHEMA_INVALID",
	} {
		// An invalid path reaches domain validation only after successful decoding.
		body := `{"workspaceId":"ws_fixture","relativePath":"..","owner":"","name":"example",` + fields + `}`
		response := request(s, "POST", "/api/v1/publication-preview", body, testOrigin, cookie, csrf)
		if !strings.Contains(response.Body.String(), `"code":"`+want+`"`) {
			t.Errorf("%s: expected %s, got %s", fields, want, response.Body)
		}
	}
}

func TestHostStaticAndJSONRestrictions(t *testing.T) {
	s := fixture(t)
	r := httptest.NewRequest("GET", "http://attacker.invalid/", nil)
	w := httptest.NewRecorder()
	s.ServeHTTP(w, r)
	if w.Code != 403 {
		t.Fatal("unexpected host was accepted")
	}
	if request(s, "GET", "/build.json", "", "", nil, "").Code != 404 {
		t.Fatal("unlisted static resource was served")
	}
	if request(s, "GET", "/", "", "", nil, "").Header().Get("Content-Security-Policy") == "" {
		t.Fatal("missing CSP")
	}
	cookie, csrf := login(t, s)
	for _, body := range []string{`null`, `{}`, `{"unknown":true}`, `{"apiVersion":1} {}`, strings.Repeat("x", 70<<10)} {
		if response := request(s, "POST", "/api/v1/commands", body, testOrigin, cookie, csrf); response.Code != 400 {
			t.Fatal("invalid JSON request was accepted")
		}
	}
}

func TestOnlyOneConcurrentBootstrapSucceeds(t *testing.T) {
	s := fixture(t)
	body := fmt.Sprintf(`{"token":%q}`, s.bootstrap)
	var group sync.WaitGroup
	results := make(chan int, 12)
	for i := 0; i < 12; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			results <- request(s, "POST", "/api/v1/session/bootstrap", body, testOrigin, nil, "").Code
		}()
	}
	group.Wait()
	close(results)
	succeeded := 0
	for code := range results {
		if code == 200 {
			succeeded++
		}
	}
	if succeeded != 1 {
		t.Fatal("bootstrap is not single-use under concurrency")
	}
}

func TestExpiredSessionIsRejected(t *testing.T) {
	s := fixture(t)
	cookie, _ := login(t, s)
	s.now = func() time.Time { return time.Now().Add(3 * time.Hour) }
	if request(s, "GET", "/api/v1/session", "", "", cookie, "").Code != 401 {
		t.Fatal("expired session was accepted")
	}
}

func TestPersistedSessionKeepsItsExpiryAndRevocationAcrossRestarts(t *testing.T) {
	directory := filepath.Join(t.TempDir(), "ui-cache")
	now := time.Now()
	start := func(after time.Duration) *Server {
		server := fixture(t)
		cache, err := openSessionCache(directory)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cache.Close() })
		server.sessionCache = cache
		server.now = func() time.Time { return now.Add(after) }
		return server
	}
	first := start(0)
	cookie, csrf := login(t, first)
	name := first.sessionFile(cookie.Value)
	raw, err := readSessionFile(first.sessionCache, name)
	if err != nil || strings.Contains(string(raw), cookie.Value) || strings.Contains(name, cookie.Value) {
		t.Fatal("the persisted session did not hash the cookie reference")
	}
	second := start(time.Hour)
	info := request(second, "GET", "/api/v1/session", "", "", cookie, "")
	if info.Code != 200 || !strings.Contains(info.Body.String(), csrf) || !strings.Contains(info.Body.String(), second.instance) {
		t.Fatal("a restarted instance did not resume the existing session")
	}
	launch := request(second, "POST", "/api/v1/session/bootstrap", fmt.Sprintf(`{"token":%q}`, second.bootstrap), testOrigin, cookie, "")
	if launch.Code != 200 || len(launch.Result().Cookies()) != 0 {
		t.Fatal("opening the new launch link replaced the active session")
	}
	if request(start(2*time.Hour), "GET", "/api/v1/session", "", "", cookie, "").Code != 401 {
		t.Fatal("restarting or opening a launch link extended the session expiry")
	}
	if request(second, "DELETE", "/api/v1/session", "", testOrigin, cookie, csrf).Code != 200 {
		t.Fatal("ending the restored session failed")
	}
	if request(start(time.Hour), "GET", "/api/v1/session", "", "", cookie, "").Code != 401 {
		t.Fatal("a restarted instance restored the revoked session")
	}
}

func TestSessionActivityExtendsIdleDeadlineAcrossRestarts(t *testing.T) {
	cache, err := openSessionCache(filepath.Join(t.TempDir(), "ui-cache"))
	if err != nil {
		t.Fatal(err)
	}
	defer cache.Close()
	started := time.Now().UTC().Truncate(time.Second)
	now := started
	start := func() *Server {
		s := fixture(t)
		s.sessionCache = cache
		s.now = func() time.Time { return now }
		return s
	}
	s := start()
	cookie, csrf := login(t, s)
	now = started.Add(sessionIdleTimeout - time.Minute)
	if request(s, "GET", "/api/v1/auto-sync", "", "", cookie, "").Code != 200 {
		t.Fatal("a passive poll was rejected before expiry")
	}
	const endpoint = "/api/v1/session/activity"
	if request(s, "POST", endpoint, "", "", cookie, csrf).Code != 403 ||
		request(s, "POST", endpoint, "", testOrigin, cookie, "").Code != 403 ||
		request(s, "POST", endpoint, "", testOrigin, nil, csrf).Code != 401 {
		t.Fatal("renewal did not enforce the same origin, CSRF and cookie policy")
	}
	if previous, ok := s.getSession(cookie.Value); !ok || !previous.Expires.Equal(started.Add(sessionIdleTimeout)) {
		t.Fatal("a passive or rejected request extended the idle deadline")
	}
	renewed := request(s, "POST", endpoint, "", testOrigin, cookie, csrf)
	cookies := renewed.Result().Cookies()
	deadline := now.Add(sessionIdleTimeout)
	if renewed.Code != 200 || len(cookies) != 1 || cookies[0].Value != cookie.Value ||
		!cookies[0].Expires.Equal(deadline) || cookies[0].MaxAge != int(sessionIdleTimeout/time.Second) ||
		!cookies[0].HttpOnly || cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatal("activity did not extend the original cookie with the expected protections")
	}
	resumed := start()
	now = deadline.Add(-time.Minute)
	response := request(resumed, "GET", "/api/v1/session", "", "", cookie, "")
	if response.Code != 200 || !strings.Contains(response.Body.String(), csrf) {
		t.Fatal("the restarted server lost the renewed session or changed its CSRF token")
	}
	now = deadline
	if request(resumed, "GET", "/api/v1/session", "", "", cookie, "").Code != 401 ||
		request(resumed, "POST", endpoint, "", testOrigin, cookie, csrf).Code != 401 {
		t.Fatal("an idle session remained usable or could be revived")
	}
}

type commandDeadlineWriter struct {
	*httptest.ResponseRecorder
	deadlines []time.Time
}

func (w *commandDeadlineWriter) SetWriteDeadline(at time.Time) error {
	w.deadlines = append(w.deadlines, at)
	return nil
}
func TestOnlyAuthenticatedValidatedCommandsClearShortResponseDeadline(t *testing.T) {
	s := fixture(t)
	cookie, csrf := login(t, s)
	valid := fmt.Sprintf(`{"apiVersion":1,"requestId":%q,"command":"version","mode":"execute","arguments":{}}`, application.ID("req"))
	for _, tc := range []struct {
		name, body    string
		authenticated bool
		cleared       bool
	}{
		{"valid", valid, true, true},
		{"invalid", `{"unknown":true}`, true, false},
		{"unauthenticated", valid, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", testOrigin+"/api/v1/commands", strings.NewReader(tc.body))
			r.Header.Set("Origin", testOrigin)
			r.Header.Set("Content-Type", "application/json")
			if tc.authenticated {
				r.AddCookie(cookie)
				r.Header.Set("X-Warigari-CSRF", csrf)
			}
			w := &commandDeadlineWriter{ResponseRecorder: httptest.NewRecorder()}
			s.ServeHTTP(w, r)
			if (len(w.deadlines) == 1) != tc.cleared {
				t.Fatal(w.deadlines, w.Code)
			}
			if tc.cleared && (!w.deadlines[0].IsZero() || w.Code != 200) {
				t.Fatal(w.deadlines, w.Code)
			}
		})
	}
}

func TestProjectTreeReadAcceptsLargeScopedSelection(t *testing.T) {
	t.Setenv("WARIGARI_DATA_DIR", filepath.Join(t.TempDir(), "data"))
	s := fixture(t)
	cookie, csrf := login(t, s)
	root := t.TempDir()
	created := s.app.Dispatch(t.Context(), application.Request{
		APIVersion: 1, RequestID: application.ID("req"), Command: "workspace.create", Mode: "execute",
		Arguments: map[string]any{"name": "Project tree fixture", "root": root},
	})
	if !created.OK {
		t.Fatalf("workspace could not be created: %+v", created)
	}
	raw, _ := json.Marshal(created.Data)
	var data struct {
		Receipt struct {
			WorkspaceID string `json:"workspaceId"`
		} `json:"receipt"`
	}
	if err := json.Unmarshal(raw, &data); err != nil || data.Receipt.WorkspaceID == "" {
		t.Fatalf("missing workspace ID: %s", raw)
	}
	selected := make([]string, 1600)
	for i := range selected {
		selected[i] = application.ID("repo")
	}
	body, _ := json.Marshal(application.Request{
		APIVersion: 1, RequestID: application.ID("req"), Command: "workspace.project-tree", Mode: "execute",
		WorkspaceID: data.Receipt.WorkspaceID, Arguments: map[string]any{"selected": selected},
	})
	if len(body) <= 64<<10 {
		t.Fatal("fixture did not exceed the ordinary command budget")
	}
	if denied := request(s, "POST", "/api/v1/selection", string(body), testOrigin, cookie, csrf); denied.Code != 400 {
		t.Fatal("selection endpoint accepted tree request")
	}
	selection, _ := json.Marshal(application.Request{APIVersion: 1, RequestID: application.ID("req"), Command: "setup.plan", Mode: "execute", WorkspaceID: data.Receipt.WorkspaceID, Arguments: map[string]any{"mode": "selected", "repositoryIds": selected}})
	if answer := request(s, "POST", "/api/v1/selection", string(selection), testOrigin, cookie, csrf); answer.Code != 404 || !strings.Contains(answer.Body.String(), "RESOURCE_NOT_FOUND") {
		t.Fatalf("large setup request did not reach repository validation: %d %s", answer.Code, answer.Body)
	}
	// Pin the wire limits independently of the implementation constants.
	version := fmt.Sprintf(`{"apiVersion":1,"requestId":%q,"command":"version","mode":"execute","arguments":{}}`, application.ID("req"))
	for _, tc := range []struct {
		endpoint, body string
		limit, status  int
	}{
		{"/api/v1/commands", version, 65536, 200},
		{"/api/v1/selection", string(selection), 131072, 404},
	} {
		exact := tc.body + strings.Repeat(" ", tc.limit-len(tc.body))
		if got := request(s, "POST", tc.endpoint, exact, testOrigin, cookie, csrf); got.Code != tc.status {
			t.Fatalf("%s at limit: %d %s", tc.endpoint, got.Code, got.Body)
		}
		if got := request(s, "POST", tc.endpoint, exact+" ", testOrigin, cookie, csrf); got.Code != 400 || !strings.Contains(got.Body.String(), "SCHEMA_INVALID") {
			t.Fatalf("%s above limit: %d %s", tc.endpoint, got.Code, got.Body)
		}
	}
	response := request(s, "POST", "/api/v1/project-tree", string(body), testOrigin, cookie, csrf)
	if response.Code != 200 || !strings.Contains(response.Body.String(), `"selected":[]`) {
		t.Fatalf("large tree read returned %d: %s", response.Code, response.Body.String())
	}
}
