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
	"strings"
	"sync"
	"warigari"
	"warigari/internal/adapters/discovery"
	"warigari/internal/adapters/storage"
	"warigari/internal/domain"
)

const APIVersion = 1

var Implemented = []string{"version", "doctor", "schema", "ui", "ui.check-history", "completion", "request", "upgrade", "update.status", "workspace.list", "workspace.create", "workspace.select", "workspace.set-root", "plan.list", "plan.show", "plan.apply", "plan.cancel", "storage.status", "storage.backups", "storage.restore", "scan", "scan.register", "category.list", "category.add", "category.rename", "category.move", "category.edit", "category.remove", "repo.list", "repo.add", "repo.publish", "repo.rename", "repo.move", "repo.edit", "repo.bind", "repo.remove", "repo.remove-checkout", "workspace.remove", "trash.list", "trash.restore", "operation.list", "operation.show", "operation.resume", "operation.cancel", "plan.resolve", "repo.status", "repo.clone", "repo.fetch", "repo.pull", "repo.push", "auth.status", "auth.login", "auth.select", "github.list", "github.branches", "gitlab.account", "gitlab.projects", "gitlab.branches", "gitlab.access", "gitlab.placements", "github.create", "operation.retry", "sync.connect", "sync.create", "sync.status", "sync.placements", "sync.recovery", "sync.upload", "sync.download", "workspace.attach", "workspace.reconcile", "workspace.export", "workspace.import", "workspace.bundle-export", "workspace.bundle-import", "workspace.restore-selection", "category.place", "repo.place", "orphan.remove",
	"vault.status", "vault.list", "vault.init", "vault.add", "vault.update", "vault.import", "vault.remove", "vault.unlock", "vault.lock", "vault.upload", "vault.download", "vault.restore", "vault.run", "vault.merge-preview", "vault.merge", "operation.history", "workspace.readiness", "environment.save", "environment.show", "environment.inventory", "environment.inspect", "environment.verify", "environment.plan", "environment.apply", "setup.inspect", "setup.plan", "setup.resume", "setup.progress", "setup.verify", "setup.cancel", "setup.apply", "workspace.update", "workspace.health", "workspace.activity", "workspace.handoff-check", "workspace.rehearse", "workspace.remote-access", "workspace.restore-review", "workspace.project-tree", "workspace.restore-next", "workspace.restore-overview", "workspace.restore-manifest", "workspace.restore-capture", "workspace.restore-pinned", "workspace.repos-import", "workspace.repos-export", "workspace.restore-progress", "workspace.restore-apply", "workspace.restore-outcome", "repo.gitlab", "repo.set-gitlab", "workspace.gitlab-export", "workspace.gitlab-import",
	"catalog.migrate", "catalog.source", "session.list", "session.save", "profile.list", "profile.save", "profile.review", "profile.restore-overview", "profile.apply", "profile.progress"}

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

// Service composes metadata, workspace operations, and the local credential vault.
type Service struct {
	Lookup          func(string) (string, error)
	ConfigDir       func() (string, error)
	CacheDir        func() (string, error)
	HomeDir         func() (string, error)
	Env             func(string) string
	OS              string
	Arch            string
	Store           *storage.Store
	AutoSyncEnabled bool
	storeMu         sync.Mutex
}

func New() *Service {
	return &Service{Lookup: exec.LookPath, ConfigDir: os.UserConfigDir, CacheDir: os.UserCacheDir, HomeDir: os.UserHomeDir, Env: os.Getenv, OS: runtime.GOOS, Arch: runtime.GOARCH}
}

func (s *Service) Version() map[string]any {
	version := map[string]any{"version": warigari.Version(), "apiVersion": APIVersion, "schemaVersion": 1, "phase": 10, "platform": s.OS, "architecture": s.Arch, "implementedCommands": Implemented, "packaged": filepath.IsAbs(s.Env("WARIGARI_PACKAGE_LAUNCH"))}
	if s.SupportsArchiveUpdates() {
		version["archiveUpdates"] = true
	}
	return version
}

type Check struct {
	Name    string `json:"name"`
	Status  string `json:"status"`
	Path    string `json:"path,omitempty"`
	Message string `json:"message"`
}

type dataDirectory struct {
	path            string
	baseAvailable   bool
	invalidOverride bool
}

func (s *Service) resolveDataDirectory() dataDirectory {
	home, homeErr := s.HomeDir()
	var base string
	switch s.OS {
	case "windows":
		base = s.Env("LOCALAPPDATA")
	case "darwin":
		if homeErr == nil {
			base = filepath.Join(home, "Library", "Application Support")
		}
	default:
		base = s.Env("XDG_DATA_HOME")
		if base == "" && homeErr == nil {
			base = filepath.Join(home, ".local", "share")
		}
	}
	resolved := dataDirectory{baseAvailable: filepath.IsAbs(base)}
	if resolved.baseAvailable {
		resolved.path = filepath.Join(base, "warigari")
	}
	if override := s.Env("WARIGARI_DATA_DIR"); override != "" {
		resolved.invalidOverride = !filepath.IsAbs(override)
		if resolved.invalidOverride {
			resolved.path = ""
		} else {
			resolved.path = filepath.Clean(override)
		}
	}
	return resolved
}

// UISessionCache keeps browser state private to this data profile and outside the catalog.
func (s *Service) UISessionCache() (string, error) {
	store, err := s.stateStore()
	if err != nil {
		return "", err
	}
	cache, err := s.CacheDir()
	if err != nil || !filepath.IsAbs(cache) {
		return "", domain.Fail("IO_FAILED", "The user cache directory could not be resolved.")
	}
	key := store.Directory
	if s.OS == "windows" {
		key = strings.ToLower(key)
	}
	key = strings.TrimPrefix(domain.Digest([]byte(key)), "sha256:")
	return filepath.Join(cache, "warigari", "ui-sessions", key), nil
}

func missingToolHint(osName, tool string) string {
	switch tool {
	case "git":
		switch osName {
		case "windows":
			return "Install Git for Git/GitHub operations (e.g. `winget install Git.Git`)."
		case "darwin":
			return "Install Git for Git/GitHub operations (e.g. `xcode-select --install` or `brew install git`)."
		default:
			return "Install Git for Git/GitHub operations using your system package manager."
		}
	case "gh":
		switch osName {
		case "windows":
			return "Install GitHub CLI for GitHub sync and listings (e.g. `winget install GitHub.cli`)."
		case "darwin":
			return "Install GitHub CLI for GitHub sync and listings (e.g. `brew install gh`)."
		default:
			return "Install GitHub CLI (gh) for GitHub sync and listings."
		}
	case "ssh":
		if osName == "windows" {
			return "Install OpenSSH Client for SSH Git remotes (Windows Optional Features)."
		}
		return "Install OpenSSH client for SSH Git remotes."
	default:
		return "Install this tool for Git/GitHub operations."
	}
}

func (s *Service) Doctor() map[string]any {
	checks := []Check{}
	ready := true
	for _, tool := range []string{"git", "gh", "ssh"} {
		location, err := s.Lookup(tool)
		if err != nil {
			checks = append(checks, Check{tool, "missing", "", missingToolHint(s.OS, tool)})
			ready = false
		} else {
			checks = append(checks, Check{tool, "available", location, "Executable found. Authentication is not inspected by diagnostics."})
		}
	}
	locations := map[string]string{}
	config, configErr := s.ConfigDir()
	cache, cacheErr := s.CacheDir()
	data := s.resolveDataDirectory()
	for _, location := range []struct {
		name, path string
		available  bool
	}{
		{"config", filepath.Join(config, "warigari"), configErr == nil && filepath.IsAbs(config)},
		{"data", data.path, data.baseAvailable},
		{"cache", filepath.Join(cache, "warigari"), cacheErr == nil && filepath.IsAbs(cache)},
	} {
		if !location.available {
			checks = append(checks, Check{location.name, "unavailable", "", "An absolute platform directory could not be resolved."})
			ready = false
		} else {
			locations[location.name] = location.path
		}
	}
	supported := (s.OS == "windows" || s.OS == "linux" || s.OS == "darwin") && (s.Arch == "amd64" || s.Arch == "arm64")
	if data.invalidOverride {
		delete(locations, "data")
		ready = false
		checks = append(checks, Check{"data", "unavailable", "", "WARIGARI_DATA_DIR must be absolute."})
	} else if data.path != "" {
		locations["data"] = data.path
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
