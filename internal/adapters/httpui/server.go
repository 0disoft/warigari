// Package httpui is the authenticated loopback transport for the shared service.
package httpui

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"mime"
	"net/http"
	"net/url"
	"os"
	"path"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"time"
	"warigari"
	"warigari/internal/application"
	"warigari/internal/domain"
)

type Server struct {
	origin                 string
	host                   string
	port                   string
	instance               string
	assets                 fs.FS
	app                    *application.Service
	mu                     sync.Mutex
	bootstrap              string
	sessions               map[string]session
	sessionCache           *os.Root
	autoSync               autoSyncActivity
	catalogUpload          application.CatalogUploadActivity
	catalogUploadChanged   chan struct{}
	archiveAutoUpdate      bool
	archiveUpdate          archiveUpdateActivity
	loginTrace             *loginTrace
	attempts               int
	window                 time.Time
	now                    func() time.Time
	openFolder             func(context.Context, string) error
	openRepositoryTool     func(context.Context, string, string) error
	pickingWorkspaceFolder bool
	toolPrefs              ToolPreferences
	toolPrefsLoaded        bool
	controlToken           string
	stopFunc               func()
	autoSyncTrigger        chan struct{}
	approvedJobQueue       chan string
}

func secret() string {
	var value [32]byte
	if _, err := rand.Read(value[:]); err != nil {
		panic("system randomness is unavailable")
	}
	return base64.RawURLEncoding.EncodeToString(value[:])
}

func New(origin string, assets fs.FS, app *application.Service) (*Server, error) {
	address, err := url.Parse(origin)
	if err != nil || address.Scheme != "http" || address.Hostname() != "127.0.0.1" || address.Port() == "" || address.User != nil || address.Path != "" || address.RawQuery != "" || address.Fragment != "" {
		return nil, fmt.Errorf("the UI requires an exact loopback origin")
	}
	if err := VerifyAssets(assets); err != nil {
		return nil, err
	}
	server := &Server{
		origin: origin, host: address.Host, port: address.Port(), instance: application.ID("req"),
		assets: assets, app: app, bootstrap: secret(), sessions: make(map[string]session), now: time.Now, openFolder: openFolder,
		toolPrefs: defaultToolPreferences(), autoSyncTrigger: make(chan struct{}, 1), catalogUploadChanged: make(chan struct{}, 1), approvedJobQueue: make(chan string, 16),
	}
	server.openRepositoryTool = func(ctx context.Context, tool, directory string) error {
		prefs := server.currentToolPreferences()
		preferred := prefs.Terminal
		if tool == "editor" {
			preferred = prefs.Editor
		}
		return openRepositoryToolWithPreference(ctx, tool, preferred, directory)
	}
	return server, nil
}

// VerifyAssets checks the embedded UI build before serving or verifying an upgrade.
func VerifyAssets(assets fs.FS) error {
	var build struct {
		Version string `json:"version"`
	}
	data, err := fs.ReadFile(assets, "build.json")
	if err != nil || json.Unmarshal(data, &build) != nil || build.Version != warigari.Version() {
		return fmt.Errorf("UI assets are missing or do not match the binary; run bun run build")
	}
	if _, err := fs.ReadFile(assets, "index.html"); err != nil {
		return fmt.Errorf("UI assets are incomplete; run bun run build")
	}
	return nil
}

// LaunchURL is a one-time secret for an intentional browser launch, never a log URL.
func (s *Server) LaunchURL() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.origin + "/#bootstrap=" + s.bootstrap
}

func (s *Server) write(w http.ResponseWriter, status int, result application.Result) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(result)
}

func (s *Server) fail(w http.ResponseWriter, status int, code, message string) {
	s.write(w, status, application.Failure(application.ID("req"), code, message))
}

func (s *Server) sessionResponse(w http.ResponseWriter, current session) {
	s.write(w, 200, application.Success(application.ID("req"), map[string]any{
		"csrfToken": current.CSRF, "expiresAt": current.Expires.UTC().Format(time.RFC3339), "instanceId": s.instance,
	}))
}

func (s *Server) renewSession(w http.ResponseWriter, value string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// Logout or another request may have changed the session since authentication.
	current, found := s.getSession(value)
	if !found {
		s.fail(w, 401, "LOCAL_SESSION_REQUIRED", "The local session has expired or ended.")
		return
	}
	current.Expires = s.now().Add(sessionIdleTimeout)
	if err := s.saveSession(value, current, true); err != nil {
		s.fail(w, http.StatusServiceUnavailable, "IO_FAILED", "The local session could not be renewed.")
		return
	}
	setSessionCookie(w, value, current)
	s.sessionResponse(w, current)
}

func setSessionCookie(w http.ResponseWriter, value string, current session) {
	http.SetCookie(w, &http.Cookie{
		Name: "warigari_session", Value: value, Path: "/api/v1", HttpOnly: true, SameSite: http.SameSiteStrictMode,
		MaxAge: int(sessionIdleTimeout / time.Second), Expires: current.Expires,
	})
}

func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self'; connect-src 'self'; base-uri 'none'; frame-ancestors 'none'; form-action 'none'")
	if r.Host != s.host || (r.Header.Get("Origin") != "" && r.Header.Get("Origin") != s.origin) {
		s.fail(w, http.StatusForbidden, "ORIGIN_REJECTED", "This request does not match the local UI origin.")
		return
	}
	if !strings.HasPrefix(r.URL.Path, "/api/") {
		s.static(w, r)
		return
	}
	if strings.HasPrefix(r.URL.Path, "/api/v1/control/") {
		s.handleControl(w, r)
		return
	}
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" && site != "none" {
		s.fail(w, http.StatusForbidden, "ORIGIN_REJECTED", "Cross-origin local API requests are not accepted.")
		return
	}
	if r.Method != http.MethodGet && r.Header.Get("Origin") != s.origin {
		s.fail(w, http.StatusForbidden, "ORIGIN_REJECTED", "Mutations require the exact local UI origin.")
		return
	}
	if r.URL.Path == "/api/v1/session/bootstrap" {
		if r.Method != http.MethodPost {
			s.fail(w, 405, "INVALID_ARGUMENT", "Use POST for session bootstrap.")
			return
		}
		s.openSession(w, r)
		return
	}
	cookieName := "warigari_session"
	if r.URL.Path == "/api/v2/jobs" {
		cookieName = "warigari_job_session"
	}
	cookie, err := r.Cookie(cookieName)
	if err != nil {
		s.fail(w, 401, "LOCAL_SESSION_REQUIRED", "Connect using the local launch link.")
		return
	}
	s.mu.Lock()
	current, present := s.getSession(cookie.Value)
	s.mu.Unlock()
	if !present {
		s.fail(w, 401, "LOCAL_SESSION_REQUIRED", "The local session has expired or ended.")
		return
	}
	if r.Method != http.MethodGet && subtle.ConstantTimeCompare([]byte(current.CSRF), []byte(r.Header.Get("X-Warigari-CSRF"))) != 1 {
		s.fail(w, 403, "ORIGIN_REJECTED", "A valid local CSRF token is required.")
		return
	}
	switch r.URL.Path {
	case "/api/v1/session/jobs":
		if r.Method != http.MethodPost {
			s.fail(w, 405, "INVALID_ARGUMENT", "Use POST to enable the approved job session.")
			return
		}
		http.SetCookie(w, &http.Cookie{
			Name: "warigari_job_session", Value: cookie.Value, Path: "/api/v2", HttpOnly: true,
			SameSite: http.SameSiteStrictMode, Expires: current.Expires,
		})
		w.WriteHeader(http.StatusNoContent)
	case "/api/v1/session/activity":
		if r.Method != http.MethodPost {
			s.fail(w, 405, "INVALID_ARGUMENT", "Use POST to record user activity.")
			return
		}
		s.renewSession(w, cookie.Value)
	case "/api/v1/session":
		switch r.Method {
		case http.MethodGet:
			s.sessionResponse(w, current)
		case http.MethodDelete:
			s.mu.Lock()
			err := s.revokeSession(cookie.Value)
			s.mu.Unlock()
			if err != nil {
				s.fail(w, http.StatusServiceUnavailable, "IO_FAILED", "The local session could not be ended.")
				return
			}
			http.SetCookie(w, &http.Cookie{Name: "warigari_session", Value: "", Path: "/api/v1", HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: -1})
			s.write(w, 200, application.Success(application.ID("req"), map[string]any{"ended": true}))
		default:
			s.fail(w, 405, "INVALID_ARGUMENT", "This session method is not supported.")
		}
	case "/api/v1/version", "/api/v1/schema":
		if r.Method != http.MethodGet {
			s.fail(w, 405, "INVALID_ARGUMENT", "Use GET for this resource.")
			return
		}
		command := strings.TrimPrefix(r.URL.Path, "/api/v1/")
		s.write(w, 200, s.app.Execute(application.ID("req"), command))
	case "/api/v1/auto-sync":
		if r.Method != http.MethodGet {
			s.fail(w, 405, "INVALID_ARGUMENT", "Use GET for this resource.")
			return
		}
		activity := s.autoSyncStatus()
		if r.Header.Get("X-Warigari-Observe") == "1" {
			// Browsers can wait for the next revision. Sample through the shared
			// observer and return a heartbeat even if no local metadata changed.
			stamp := r.Header.Get("X-Warigari-After")
			for attempt := 0; ; attempt++ {
				activity.Revisions, _ = s.app.ObserveWorkbench(r.Context())
				current := domain.Hash(activity)
				w.Header().Set("X-Warigari-Revision", current)
				if stamp != current || activity.Revisions == nil || attempt >= 5 {
					break
				}
				select {
				case <-r.Context().Done():
					return
				case <-time.After(2 * time.Second):
				}
				s.mu.Lock()
				_, alive := s.getSession(cookie.Value)
				s.mu.Unlock()
				if !alive {
					s.fail(w, 401, "LOCAL_SESSION_REQUIRED", "Reconnect to the local UI.")
					return
				}
				activity = s.autoSyncStatus()
			}
		}
		activity = s.catalogView(r.Context(), activity, r.Header.Get("X-Warigari-Check-Details") == "1")
		s.write(w, 200, application.Success(application.ID("req"), activity))
	case "/api/v1/auto-upload":
		s.catalogAutoUploadHandler(w, r)
	case "/api/v1/auto-sync/check":
		if r.Method != http.MethodPost {
			s.fail(w, 405, "INVALID_ARGUMENT", "Use POST to trigger a catalog check.")
			return
		}
		if !s.app.AutoSyncEnabled {
			s.fail(w, 409, "PRECONDITION_FAILED", "Automatic catalog checks are disabled for this UI session.")
			return
		}
		s.triggerAutoSync()
		s.write(w, 200, application.Success(application.ID("req"), map[string]bool{"triggered": true}))
	case "/api/v1/archive-update":
		if r.Method != http.MethodGet {
			s.fail(w, 405, "INVALID_ARGUMENT", "Use GET for this resource.")
			return
		}
		s.write(w, 200, application.Success(application.ID("req"), s.archiveUpdateStatus()))
	case "/api/v1/login-startup":
		if r.Method != http.MethodGet {
			s.fail(w, 405, "INVALID_ARGUMENT", "Use GET for this resource.")
			return
		}
		s.write(w, 200, application.Success(application.ID("req"), readLoginStartup(r.Context())))
	case "/api/v1/tool-preferences":
		s.toolPreferencesHandler(w, r)
	case "/api/v1/vault":
		s.vaultHandler(w, r)
	case "/api/v1/git-progress":
		if r.Method != http.MethodGet {
			s.fail(w, 405, "INVALID_ARGUMENT", "Use GET to read Git progress.")
			return
		}
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || len(query) != 1 || len(query["planId"]) != 1 {
			s.fail(w, 400, "INVALID_ARGUMENT", "Provide one Git plan ID.")
			return
		}
		s.writeCommandResult(w, s.app.GitProgress(r.Context(), query.Get("planId")))
	case "/api/v1/operation-history":
		s.operationHistory(w, r)
	case "/api/v1/sync-history":
		if r.Method != http.MethodGet {
			s.fail(w, 405, "INVALID_ARGUMENT", "Use GET to read catalog transfer history.")
			return
		}
		s.writeCommandResult(w, s.app.SyncTransferHistory(r.Context()))
	case "/api/v1/publication-preview":
		s.publicationPreview(w, r)
	case "/api/v1/repository-archives":
		if r.Method != http.MethodGet {
			s.fail(w, 405, "INVALID_ARGUMENT", "Use GET to check repository archives.")
			return
		}
		query, err := url.ParseQuery(r.URL.RawQuery)
		workspaceIDs := query["workspaceId"]
		if err != nil || len(query) != 1 || len(workspaceIDs) != 1 || workspaceIDs[0] == "" {
			s.fail(w, 400, "INVALID_ARGUMENT", "Provide one workspace ID to check repository archives.")
			return
		}
		s.writeCommandResult(w, s.app.RepositoryArchives(r.Context(), workspaceIDs[0]))
	case "/api/v1/restore-selection":
		s.restoreSelection(w, r)
	case "/api/v1/restore-inventory":
		s.restoreInventory(w, r)
	case "/api/v1/restore-review":
		s.reviewSavedRestore(w, r)
	case "/api/v1/offline-package":
		s.offlinePackage(w, r)
	case "/api/v1/workspace-transfer":
		s.workspaceTransfer(w, r)
	case "/api/v1/workspace-bundle":
		s.workspaceBundle(w, r)
	case "/api/v1/workspace-folder":
		s.workspaceFolder(w, r)
	case "/api/v1/repository-folder":
		if r.Method != http.MethodPost {
			s.fail(w, 405, "INVALID_ARGUMENT", "Use POST to open a repository folder.")
			return
		}
		var body struct {
			Review       string `json:"review,omitempty"`
			WorkspaceID  string `json:"workspaceId"`
			RepositoryID string `json:"repositoryId"`
			Action       string `json:"action,omitempty"`
		}
		if !s.decode(w, r, &body) {
			return
		}
		if body.WorkspaceID == "" || body.RepositoryID == "" {
			s.fail(w, 400, "INVALID_ARGUMENT", "Provide workspace and repository IDs.")
			return
		}
		var open func(context.Context, string) error
		switch body.Action {
		case "", "folder":
			open = s.openFolder
		case "prepared-terminal", "prepared-editor":
			a, err := s.app.Activation(r.Context(), body.WorkspaceID, body.RepositoryID)
			if err != nil || !a.CanLaunch || body.Review == "" || body.Review != a.Report.Review {
				s.fail(w, 409, "PLAN_STALE", "Recheck the project environment before opening it.")
				return
			}
			prefs := s.currentToolPreferences()
			tool, preferred := "terminal", prefs.Terminal
			if body.Action == "prepared-editor" {
				tool, preferred = "editor", prefs.Editor
			}
			cmd := repositoryToolCommandWithPreference(runtime.GOOS, tool, preferred, a.Directory)
			handedOff, err := startPreparedTool(r.Context(), cmd, a.ChildEnvironment(os.Environ()))
			if err != nil {
				s.fail(w, 400, "IO_FAILED", "The selected desktop application could not open this project.")
				return
			}
			s.write(w, 200, application.Success(application.ID("req"), map[string]bool{"opened": true, "launcherExited": handedOff}))
			return
		case "terminal", "editor":
			open = func(ctx context.Context, path string) error {
				return s.openRepositoryTool(ctx, body.Action, path)
			}
		case "path":
		default:
			s.fail(w, 400, "INVALID_ARGUMENT", "Select a supported repository folder action.")
			return
		}
		s.writeCommandResult(w, s.app.AccessRepositoryFolder(r.Context(), body.WorkspaceID, body.RepositoryID, open))
	case "/api/v1/commands", "/api/v1/handoff-comparison", "/api/v1/project-tree", "/api/v1/selection":
		if r.Method != http.MethodPost {
			s.fail(w, 405, "INVALID_ARGUMENT", "Use POST for command requests.")
			return
		}
		s.command(w, r)
	case "/api/v2/jobs":
		s.approvedJob(w, r)
	default:
		s.fail(w, 404, "RESOURCE_NOT_FOUND", "This API resource is not available.")
	}
}

func (s *Server) decode(w http.ResponseWriter, r *http.Request, value any) bool {
	return s.decodeLimited(w, r, value, 64<<10)
}

func (s *Server) decodeLimited(w http.ResponseWriter, r *http.Request, value any, maxBytes int64) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		s.fail(w, 400, "INVALID_ARGUMENT", "Use application/json for this request.")
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxBytes)
	data, err := io.ReadAll(r.Body)
	defer clear(data)
	if err != nil {
		s.fail(w, 400, "SCHEMA_INVALID", "The request is unreadable or exceeds its size limit.")
		return false
	}
	parsed, err := domain.Parse(data)
	if err != nil {
		s.fail(w, 400, "SCHEMA_INVALID", "The request must be strict JSON without duplicate members.")
		return false
	}
	// DisallowUnknownFields still folds case. Check the exact top-level tags
	// before binding typed requests. Raw command envelopes have their own schema.
	if typ := reflect.TypeOf(value).Elem(); typ.Kind() == reflect.Struct {
		fields := make(map[string]bool, typ.NumField())
		for _, field := range reflect.VisibleFields(typ) {
			name, _, _ := strings.Cut(field.Tag.Get("json"), ",")
			if name != "" && name != "-" {
				fields[name] = true
			}
		}
		object, ok := parsed.(map[string]any)
		if !ok {
			s.fail(w, 400, "SCHEMA_INVALID", "The request must be a JSON object.")
			return false
		}
		for key := range object {
			if !fields[key] {
				s.fail(w, 400, "SCHEMA_INVALID", "Use the exact supported request field names.")
				return false
			}
		}
	}
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		s.fail(w, 400, "SCHEMA_INVALID", "The request does not match the supported JSON shape.")
		return false
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		s.fail(w, 400, "SCHEMA_INVALID", "The request must contain exactly one JSON object.")
		return false
	}
	return true
}

func (s *Server) openSession(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Token string `json:"token"`
	}
	if !s.decode(w, r, &body) {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.now().Sub(s.window) >= time.Minute {
		s.attempts = 0
		s.window = s.now()
	}
	if s.attempts >= 8 {
		w.Header().Set("Retry-After", "60")
		s.fail(w, 429, "LOCAL_SESSION_REQUIRED", "Too many invalid bootstrap attempts. Try again later.")
		return
	}
	if s.bootstrap == "" || subtle.ConstantTimeCompare([]byte(body.Token), []byte(s.bootstrap)) != 1 {
		s.attempts++
		s.fail(w, 401, "LOCAL_SESSION_REQUIRED", "The bootstrap link is invalid or has already been used.")
		return
	}
	if cookie, err := r.Cookie("warigari_session"); err == nil {
		if current, found := s.getSession(cookie.Value); found {
			s.bootstrap = ""
			s.sessionResponse(w, current)
			return
		}
	}
	value := secret()
	current := session{CSRF: secret(), Expires: s.now().Add(sessionIdleTimeout)}
	if err := s.saveSession(value, current, false); err != nil {
		s.fail(w, http.StatusServiceUnavailable, "IO_FAILED", "The local session could not be saved.")
		return
	}
	s.bootstrap = ""
	setSessionCookie(w, value, current)
	s.sessionResponse(w, current)
}

func (s *Server) command(w http.ResponseWriter, r *http.Request) {
	var raw json.RawMessage
	selectionOnly := r.URL.Path == "/api/v1/selection"
	comparisonOnly := r.URL.Path == "/api/v1/handoff-comparison"
	treeOnly := r.URL.Path == "/api/v1/project-tree"
	limit := int64(warigari.DefaultRequestBytes)
	if selectionOnly {
		limit = warigari.LargeSelectionRequestBytes
	}
	if treeOnly || comparisonOnly {
		limit = 2 << 20
	}
	if !s.decodeLimited(w, r, &raw, limit) {
		return
	}
	body, err := application.DecodeRequest(raw)
	if err != nil {
		code := "SCHEMA_INVALID"
		var fault *domain.Fault
		if errors.As(err, &fault) {
			code = fault.Code
		}
		s.fail(w, 400, code, "The request does not match the command contract.")
		return
	}
	if selectionOnly && !application.LargeSelection(body.Command) {
		s.fail(w, 400, "INVALID_ARGUMENT", "This endpoint accepts setup plans and handoff checks only.")
		return
	}
	if comparisonOnly && (body.Command != "profile.restore-overview" || body.Arguments["compare"] != true || body.Arguments["snapshot"] == nil) {
		s.fail(w, 400, "INVALID_ARGUMENT", "Use this resource to compare a session snapshot.")
		return
	}
	if treeOnly && body.Command != "workspace.project-tree" {
		s.fail(w, 400, "INVALID_ARGUMENT", "Use this resource to read project tree pages.")
		return
	}
	// Git work can outlive the shell's short response deadline. Authentication,
	// origin/CSRF checks, bounded decoding, and request validation have completed.
	if err := http.NewResponseController(w).SetWriteDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
		s.fail(w, 503, "IO_FAILED", "The local command response could not be prepared.")
		return
	}
	ctx := r.Context()
	if body.Command == "workspace.update" || body.Command == "workspace.update-flow" || body.Command == "workspace.update-page" {
		ctx = application.WithUpdateProcess(ctx, s.instance, s.archiveUpdateStatus().InstalledVersion)
	}
	s.writeCommandResult(w, s.app.Dispatch(ctx, body))
}

func (s *Server) writeCommandResult(w http.ResponseWriter, result application.Result) {
	status := 200
	if !result.OK {
		switch result.Errors[0].Code {
		case "RESOURCE_NOT_FOUND", "VAULT_ENTRY_MISSING", "VAULT_NOT_FOUND":
			status = 404
		case "SCHEMA_INVALID", "UNKNOWN_FIELD", "INVALID_ARGUMENT", "UNKNOWN_COMMAND", "PATH_INVALID":
			status = 400
		case "VAULT_KEY_INVALID", "VAULT_LOCKED":
			status = 403
		case "PLAN_STALE", "PLAN_BLOCKED", "JOB_REQUIRED", "PLAN_DEVICE_MISMATCH", "PATH_CONFLICT", "NAME_CONFLICT", "BINDING_AMBIGUOUS", "SCAN_ROOT_IS_REPOSITORY", "USER_SELECTION_REQUIRED", "REQUEST_ID_REUSED", "STATE_LOCKED",
			"VAULT_EXISTS", "VAULT_CONFLICT", "VAULT_NOT_INITIALIZED", "VAULT_SCOPE_CHANGED":
			status = 409
		default:
			status = 503
		}
	}
	s.write(w, status, result)
}

func (s *Server) static(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		s.fail(w, 405, "INVALID_ARGUMENT", "Static content is read-only.")
		return
	}
	name := strings.TrimPrefix(r.URL.Path, "/")
	if name == "" {
		name = "index.html"
	}
	if !fs.ValidPath(name) || (name != "index.html" && name != "favicon.svg" && !strings.HasPrefix(name, "assets/")) {
		http.NotFound(w, r)
		return
	}
	data, err := fs.ReadFile(s.assets, name)
	if err != nil {
		http.NotFound(w, r)
		return
	}
	extension := path.Ext(name)
	contentType := mime.TypeByExtension(extension)
	if extension == ".woff2" {
		contentType = "font/woff2"
	} else if contentType == "" {
		contentType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", contentType)
	if r.Method == http.MethodGet {
		_, _ = w.Write(data)
	}
}
