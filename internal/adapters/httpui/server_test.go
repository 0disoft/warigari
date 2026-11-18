package httpui

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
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
	s := fixture(t)
	token := s.bootstrap
	if request(s, "GET", "/api/v1/version", "", "", nil, "").Code != 401 {
		t.Fatal("unauthenticated version is accessible")
	}
	cookie, csrf := login(t, s)
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.Secure || cookie.Path != "/api/v1" {
		t.Fatal("unexpected loopback cookie policy")
	}
	if request(s, "GET", "/api/v1/version", "", "", cookie, "").Code != 200 {
		t.Fatal("session is not reusable on reload")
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
