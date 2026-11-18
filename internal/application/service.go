// Package application is the shared application boundary for CLI and HTTP.
package application

import (
	"crypto/rand"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sync"
	"warigari"
	"warigari/internal/adapters/discovery"
	"warigari/internal/adapters/storage"
)

const APIVersion = 1

var Implemented = []string{"version", "doctor", "schema", "ui", "completion", "request", "upgrade", "update.status", "workspace.list", "workspace.create", "workspace.select", "workspace.set-root", "plan.list", "plan.show", "plan.apply", "plan.cancel", "storage.status", "storage.backups", "storage.restore", "scan", "scan.register", "category.list", "category.add", "category.rename", "category.move", "category.edit", "category.remove", "repo.list", "repo.add", "repo.rename", "repo.move", "repo.edit", "repo.bind", "repo.remove", "workspace.remove", "trash.list", "trash.restore", "operation.list", "operation.show", "operation.resume", "operation.cancel", "plan.resolve", "repo.status", "repo.clone", "repo.fetch", "repo.pull", "repo.push", "auth.status", "auth.login", "auth.select", "github.list", "github.create", "operation.retry", "sync.connect", "sync.create", "sync.status", "sync.upload", "sync.download", "workspace.attach", "workspace.reconcile", "category.place", "repo.place", "orphan.remove"}

type Problem struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

type Result struct {
	APIVersion int       `json:"apiVersion"`
	RequestID  string    `json:"requestId"`
	OK         bool      `json:"ok"`
	Status     string    `json:"status"`
	Data       any       `json:"data"`
	Errors     []Problem `json:"errors"`
}

func ID(prefix string) string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("system randomness is unavailable")
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%s_%x-%x-%x-%x-%x", prefix, b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

func Success(requestID string, data any) Result {
	return Result{APIVersion, requestID, true, "succeeded", data, []Problem{}}
}

func Failure(requestID, code, message string) Result {
	if !validRequestID.MatchString(requestID) {
		requestID = ID("req")
	}
	return Result{APIVersion, requestID, false, "failed", map[string]any{}, []Problem{{code, message}}}
}

func (r Result) ExitCode() int {
	if r.Status == "partially-succeeded" {
		return 6
	}
	if r.Status == "cancelled" || r.Status == "interrupted" {
		return 130
	}
	if r.OK {
		return 0
	}
	if len(r.Errors) == 0 {
		return 1
	}
	return warigari.ErrorExitCode(r.Errors[0].Code)
}

// Service composes metadata and workspace operations; credentials remain external.
type Service struct {
	Lookup    func(string) (string, error)
	ConfigDir func() (string, error)
	CacheDir  func() (string, error)
	HomeDir   func() (string, error)
	Env       func(string) string
	OS        string
	Arch      string
	Store     *storage.Store
	storeMu   sync.Mutex
}

func New() *Service {
	return &Service{Lookup: exec.LookPath, ConfigDir: os.UserConfigDir, CacheDir: os.UserCacheDir, HomeDir: os.UserHomeDir, Env: os.Getenv, OS: runtime.GOOS, Arch: runtime.GOARCH}
}

func (s *Service) Version() map[string]any {
	return map[string]any{"version": warigari.Version(), "apiVersion": APIVersion, "schemaVersion": 1, "phase": 10, "platform": s.OS, "architecture": s.Arch, "implementedCommands": Implemented, "packaged": filepath.IsAbs(s.Env("WARIGARI_PACKAGE_LAUNCH"))}
}

type Check struct {
	Name    string `json:"name"`
	Status  string `json:"status"`
	Path    string `json:"path,omitempty"`
	Message string `json:"message"`
}

func (s *Service) Doctor() map[string]any {
	checks := []Check{}
	ready := true
	for _, tool := range []string{"git", "gh", "ssh"} {
		location, err := s.Lookup(tool)
		if err != nil {
			checks = append(checks, Check{tool, "missing", "", "Install this tool for Git/GitHub operations."})
			ready = false
		} else {
			checks = append(checks, Check{tool, "available", location, "Executable found. Authentication is not inspected by diagnostics."})
		}
	}
	locations := map[string]string{}
	config, configErr := s.ConfigDir()
	cache, cacheErr := s.CacheDir()
	home, homeErr := s.HomeDir()
	data := ""
	var dataErr error
	switch s.OS {
	case "windows":
		data = s.Env("LOCALAPPDATA")
		if data == "" {
			dataErr = fmt.Errorf("LOCALAPPDATA is unavailable")
		}
	case "darwin":
		if homeErr == nil {
			data = filepath.Join(home, "Library", "Application Support")
		} else {
			dataErr = homeErr
		}
	default:
		data = s.Env("XDG_DATA_HOME")
		if data == "" {
			if homeErr == nil {
				data = filepath.Join(home, ".local", "share")
			} else {
				dataErr = homeErr
			}
		}
	}
	for _, location := range []struct {
		name, value string
		err         error
	}{{"config", config, configErr}, {"data", data, dataErr}, {"cache", cache, cacheErr}} {
		if location.err != nil || !filepath.IsAbs(location.value) {
			checks = append(checks, Check{location.name, "unavailable", "", "An absolute platform directory could not be resolved."})
			ready = false
		} else {
			locations[location.name] = filepath.Join(location.value, "warigari")
		}
	}
	supported := (s.OS == "windows" || s.OS == "linux" || s.OS == "darwin") && (s.Arch == "amd64" || s.Arch == "arm64")
	if override := s.Env("WARIGARI_DATA_DIR"); override != "" {
		if filepath.IsAbs(override) {
			locations["data"] = filepath.Clean(override)
		} else {
			delete(locations, "data")
			ready = false
			checks = append(checks, Check{"data", "unavailable", "", "WARIGARI_DATA_DIR must be absolute."})
		}
	}
	if !supported {
		ready = false
		checks = append(checks, Check{"platform", "unsupported", "", "This OS/CPU does not have a supported distribution target."})
	}
	return map[string]any{"version": warigari.Version(), "platform": s.OS, "architecture": s.Arch, "ready": ready, "checks": checks, "directories": locations, "writesPerformed": false, "authenticationInspected": false, "discoveryLimits": discovery.DefaultLimits}
}

func (s *Service) Execute(requestID, command string) Result {
	switch command {
	case "version":
		return Success(requestID, s.Version())
	case "doctor":
		return Success(requestID, s.Doctor())
	case "schema":
		data := warigari.Contracts()
		data["implementedCommands"] = Implemented
		data["automation"] = warigari.Automation()
		return Success(requestID, data)
	default:
		var catalog struct {
			Commands []struct {
				ID string `json:"id"`
			} `json:"commands"`
		}
		encoded, _ := json.Marshal(warigari.Contracts()["commands"])
		_ = json.Unmarshal(encoded, &catalog)
		for _, entry := range catalog.Commands {
			if entry.ID == command {
				return Failure(requestID, "FEATURE_UNAVAILABLE", "This command is specified but is not implemented in this build.")
			}
		}
		return Failure(requestID, "UNKNOWN_COMMAND", "Unknown command. Use the schema command to discover the interface.")
	}
}

// ValidRequestID lets transport adapters correlate validation errors safely.
func ValidRequestID(id string) bool { return validRequestID.MatchString(id) }
