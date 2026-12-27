package httpui

import (
	"context"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"time"
	"warigari/internal/application"
)

const instanceFile = "instance.json"

type UIInstance struct {
	Origin       string `json:"origin"`
	ControlToken string `json:"controlToken"`
	PID          int    `json:"pid"`
	Version      string `json:"version"`
}

type InstanceStatus struct {
	Running bool   `json:"running"`
	URL     string `json:"url,omitempty"`
	PID     int    `json:"pid,omitempty"`
	Version string `json:"version,omitempty"`
}

type LaunchHandoff struct {
	URL       string `json:"url"`
	LaunchURL string `json:"launchUrl"`
	Version   string `json:"version"`
}

func saveInstance(cache *os.Root, info UIInstance) error {
	raw, err := json.Marshal(info)
	if err != nil {
		return err
	}
	temporary := ".instance-" + secret()
	if err := createSessionFile(cache, temporary, raw); err != nil {
		return err
	}
	defer cache.Remove(temporary)
	return cache.Rename(temporary, instanceFile)
}

func readInstance(cache *os.Root) (UIInstance, error) {
	raw, err := readSessionFile(cache, instanceFile)
	if err != nil {
		return UIInstance{}, err
	}
	var info UIInstance
	if json.Unmarshal(raw, &info) != nil || info.Origin == "" || info.ControlToken == "" {
		return UIInstance{}, errors.New("invalid local UI instance record")
	}
	return info, nil
}

func clearInstance(cache *os.Root, token string) {
	if cache == nil {
		return
	}
	current, err := readInstance(cache)
	if err != nil || subtle.ConstantTimeCompare([]byte(current.ControlToken), []byte(token)) != 1 {
		return
	}
	_ = cache.Remove(instanceFile)
}

func (s *Server) handleControl(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	expected := s.controlToken
	stopFunc := s.stopFunc
	s.mu.Unlock()
	provided := r.Header.Get("X-Warigari-Control")
	if expected == "" || subtle.ConstantTimeCompare([]byte(provided), []byte(expected)) != 1 {
		s.fail(w, http.StatusForbidden, "ORIGIN_REJECTED", "A valid local control token is required.")
		return
	}
	switch r.URL.Path {
	case catalogStatusEndpoint:
		if r.Method != http.MethodGet {
			s.fail(w, 405, "INVALID_ARGUMENT", "Use GET for automatic catalog status.")
			return
		}
		s.write(w, 200, application.Success(application.ID("req"), s.catalogAutomationStatus(r.Context())))
	case "/api/v1/control/status":
		if r.Method != http.MethodGet {
			s.fail(w, 405, "INVALID_ARGUMENT", "Use GET for control status.")
			return
		}
		s.write(w, 200, application.Success(application.ID("req"), InstanceStatus{
			Running: true,
			URL:     s.origin,
			PID:     os.Getpid(),
			Version: s.app.Version()["version"].(string),
		}))
	case "/api/v1/control/launch":
		if r.Method != http.MethodPost {
			s.fail(w, 405, "INVALID_ARGUMENT", "Use POST for launch handoff.")
			return
		}
		s.mu.Lock()
		s.bootstrap = secret()
		launchURL := s.origin + "/#bootstrap=" + s.bootstrap
		s.mu.Unlock()
		s.write(w, 200, application.Success(application.ID("req"), LaunchHandoff{
			URL:       s.origin,
			LaunchURL: launchURL,
			Version:   s.app.Version()["version"].(string),
		}))
	case "/api/v1/control/stop":
		if r.Method != http.MethodPost {
			s.fail(w, 405, "INVALID_ARGUMENT", "Use POST to stop the local UI server.")
			return
		}
		s.write(w, 200, application.Success(application.ID("req"), map[string]bool{"stopping": true}))
		if stopFunc != nil {
			go stopFunc()
		}
	default:
		s.fail(w, 404, "RESOURCE_NOT_FOUND", "This control resource is not available.")
	}
}

func validControlOrigin(origin string) bool {
	const prefix = "http://127.0.0.1:"
	portText, ok := strings.CutPrefix(origin, prefix)
	if !ok {
		return false
	}
	port, err := strconv.ParseUint(portText, 10, 16)
	return err == nil && port != 0 && strconv.FormatUint(port, 10) == portText
}

func controlClient() *http.Client {
	return &http.Client{
		Timeout:       3 * time.Second,
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

func loadInstance(app *application.Service) (*os.Root, UIInstance, error) {
	cacheDir, err := app.UISessionCache()
	if err != nil {
		return nil, UIInstance{}, err
	}
	cache, err := openExistingSessionCache(cacheDir)
	if err != nil {
		return nil, UIInstance{}, err
	}
	info, err := readInstance(cache)
	if err != nil {
		_ = cache.Close()
		return nil, UIInstance{}, err
	}
	return cache, info, nil
}

var errNoControlListener = errors.New("no local UI control listener")

func connectionRefused(err error) bool {
	if runtime.GOOS == "windows" {
		// Winsock returns WSAECONNREFUSED instead of the POSIX errno.
		return errors.Is(err, syscall.Errno(10061))
	}
	return errors.Is(err, syscall.ECONNREFUSED)
}

func callControl[T any](ctx context.Context, info UIInstance, method, endpoint string) (T, error) {
	var zero T
	if !validControlOrigin(info.Origin) {
		return zero, errors.New("invalid local UI control origin")
	}
	req, err := http.NewRequestWithContext(ctx, method, info.Origin+endpoint, nil)
	if err != nil {
		return zero, err
	}
	req.Header.Set("X-Warigari-Control", info.ControlToken)
	resp, err := controlClient().Do(req)
	if connectionRefused(err) {
		return zero, errNoControlListener
	}
	if err != nil {
		return zero, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound || resp.StatusCode == http.StatusMethodNotAllowed {
		return zero, errNoControlListener
	}
	if resp.StatusCode != http.StatusOK {
		return zero, fmt.Errorf("local UI control request returned status %d", resp.StatusCode)
	}
	return decodeControlResponse[T](resp.Body)
}

const maxControlResponseBytes = 4096

func decodeControlResponse[T any](body io.Reader) (T, error) {
	var zero T
	raw, err := io.ReadAll(io.LimitReader(body, maxControlResponseBytes+1))
	if err != nil || len(raw) > maxControlResponseBytes {
		return zero, errors.New("unreadable or oversized local UI control response")
	}
	var envelope struct {
		OK   bool `json:"ok"`
		Data T    `json:"data"`
	}
	if err := json.Unmarshal(raw, &envelope); err != nil || !envelope.OK {
		return zero, errors.New("invalid local UI control response")
	}
	return envelope.Data, nil
}

// QueryInstance checks whether a Warigari UI server is currently running for this data profile.
func QueryInstance(ctx context.Context, app *application.Service) (InstanceStatus, error) {
	cache, info, err := loadInstance(app)
	if errors.Is(err, fs.ErrNotExist) {
		return InstanceStatus{Running: false}, nil
	}
	if err != nil {
		return InstanceStatus{}, err
	}
	defer cache.Close()
	status, err := callControl[InstanceStatus](ctx, info, http.MethodGet, "/api/v1/control/status")
	if errors.Is(err, errNoControlListener) {
		return InstanceStatus{}, nil
	}
	if err != nil {
		return InstanceStatus{}, err
	}
	return status, nil
}

func (h LaunchHandoff) validFor(origin string) bool {
	if h.URL != origin {
		return false
	}
	token, ok := strings.CutPrefix(h.LaunchURL, origin+"/#bootstrap=")
	if !ok || len(token) != base64.RawURLEncoding.EncodedLen(32) {
		return false
	}
	decoded, err := base64.RawURLEncoding.Strict().DecodeString(token)
	return err == nil && len(decoded) == 32
}

// RequestLaunch requests a fresh one-time launch URL from a running Warigari UI server.
func RequestLaunch(ctx context.Context, app *application.Service) (LaunchHandoff, bool, error) {
	cache, info, err := loadInstance(app)
	if errors.Is(err, fs.ErrNotExist) {
		return LaunchHandoff{}, false, nil
	}
	if err != nil {
		return LaunchHandoff{}, false, err
	}
	defer cache.Close()
	handoff, err := callControl[LaunchHandoff](ctx, info, http.MethodPost, "/api/v1/control/launch")
	if errors.Is(err, errNoControlListener) {
		return LaunchHandoff{}, false, nil
	}
	if err != nil {
		return LaunchHandoff{}, false, err
	}
	if !handoff.validFor(info.Origin) {
		return LaunchHandoff{}, false, errors.New("invalid local UI launch destination")
	}
	return handoff, true, nil
}

// RequestStop asks a running Warigari UI server to shut down gracefully.
func RequestStop(ctx context.Context, app *application.Service) (bool, error) {
	cache, info, err := loadInstance(app)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer cache.Close()
	reply, err := callControl[map[string]bool](ctx, info, http.MethodPost, "/api/v1/control/stop")
	if errors.Is(err, errNoControlListener) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !reply["stopping"] {
		return false, errors.New("local UI did not acknowledge the stop request")
	}
	return true, nil
}

// OpenBrowser opens a private handoff file without passing its bootstrap token to the OS launcher.
func OpenBrowser(ctx context.Context, app *application.Service, handoff LaunchHandoff) error {
	cacheDir, err := app.UISessionCache()
	if err != nil {
		return err
	}
	cache, err := openSessionCache(cacheDir)
	if err != nil {
		return err
	}
	defer cache.Close()
	launchFile, err := writeLaunchFile(cache, handoff.LaunchURL)
	if err != nil {
		return err
	}
	return openBrowser(ctx, launchFile)
}
