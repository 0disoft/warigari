// Package httpui is the authenticated loopback transport for the shared service.
package httpui

import (
	"bytes"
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
	"path"
	"strings"
	"sync"
	"time"
	"warigari"
	"warigari/internal/application"
	"warigari/internal/domain"
)

type session struct {
	csrf    string
	expires time.Time
}

type Server struct {
	origin    string
	host      string
	assets    fs.FS
	app       *application.Service
	mu        sync.Mutex
	bootstrap string
	sessions  map[string]session
	attempts  int
	window    time.Time
	now       func() time.Time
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
	return &Server{origin: origin, host: address.Host, assets: assets, app: app, bootstrap: secret(), sessions: make(map[string]session), now: time.Now}, nil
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
	cookie, err := r.Cookie("warigari_session")
	if err != nil {
		s.fail(w, 401, "LOCAL_SESSION_REQUIRED", "Connect using the local launch link.")
		return
	}
	s.mu.Lock()
	current, present := s.sessions[cookie.Value]
	if present && !s.now().Before(current.expires) {
		delete(s.sessions, cookie.Value)
		present = false
	}
	s.mu.Unlock()
	if !present {
		s.fail(w, 401, "LOCAL_SESSION_REQUIRED", "The local session has expired or ended.")
		return
	}
	if r.Method != http.MethodGet && subtle.ConstantTimeCompare([]byte(current.csrf), []byte(r.Header.Get("X-Warigari-CSRF"))) != 1 {
		s.fail(w, 403, "ORIGIN_REJECTED", "A valid local CSRF token is required.")
		return
	}
	switch r.URL.Path {
	case "/api/v1/session":
		switch r.Method {
		case http.MethodGet:
			s.write(w, 200, application.Success(application.ID("req"), map[string]any{"csrfToken": current.csrf, "expiresAt": current.expires.UTC().Format(time.RFC3339)}))
		case http.MethodDelete:
			s.mu.Lock()
			delete(s.sessions, cookie.Value)
			s.mu.Unlock()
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
	case "/api/v1/commands":
		if r.Method != http.MethodPost {
			s.fail(w, 405, "INVALID_ARGUMENT", "Use POST for command requests.")
			return
		}
		s.command(w, r)
	default:
		s.fail(w, 404, "RESOURCE_NOT_FOUND", "This API resource is not available.")
	}
}

func (s *Server) decode(w http.ResponseWriter, r *http.Request, value any) bool {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || mediaType != "application/json" {
		s.fail(w, 400, "INVALID_ARGUMENT", "Use application/json for this request.")
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	data, err := io.ReadAll(r.Body)
	if err != nil {
		s.fail(w, 400, "SCHEMA_INVALID", "The request is unreadable or exceeds 64 KiB.")
		return false
	}
	if _, err := domain.Parse(data); err != nil {
		s.fail(w, 400, "SCHEMA_INVALID", "The request must be strict JSON without duplicate members.")
		return false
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
	s.bootstrap = ""
	value, csrf := secret(), secret()
	expires := s.now().Add(2 * time.Hour)
	s.sessions[value] = session{csrf, expires}
	http.SetCookie(w, &http.Cookie{Name: "warigari_session", Value: value, Path: "/api/v1", HttpOnly: true, SameSite: http.SameSiteStrictMode, MaxAge: 7200, Expires: expires})
	s.write(w, 200, application.Success(application.ID("req"), map[string]any{"csrfToken": csrf, "expiresAt": expires.UTC().Format(time.RFC3339)}))
}

func (s *Server) command(w http.ResponseWriter, r *http.Request) {
	var raw json.RawMessage
	if !s.decode(w, r, &raw) {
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
	// Git work can outlive the shell's short response deadline. Authentication,
	// origin/CSRF checks, bounded decoding, and request validation have completed.
	if err := http.NewResponseController(w).SetWriteDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
		s.fail(w, 503, "IO_FAILED", "The local command response could not be prepared.")
		return
	}
	result := s.app.Dispatch(r.Context(), body)
	status := 200
	if !result.OK {
		switch result.Errors[0].Code {
		case "RESOURCE_NOT_FOUND":
			status = 404
		case "SCHEMA_INVALID", "UNKNOWN_FIELD", "INVALID_ARGUMENT", "UNKNOWN_COMMAND", "PATH_INVALID":
			status = 400
		case "PLAN_STALE", "PLAN_BLOCKED", "PLAN_DEVICE_MISMATCH", "PATH_CONFLICT", "NAME_CONFLICT", "BINDING_AMBIGUOUS", "SCAN_ROOT_IS_REPOSITORY", "USER_SELECTION_REQUIRED", "REQUEST_ID_REUSED", "STATE_LOCKED":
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
	contentType := mime.TypeByExtension(path.Ext(name))
	if contentType == "" {
		contentType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", contentType)
	if r.Method == http.MethodGet {
		_, _ = w.Write(data)
	}
}
