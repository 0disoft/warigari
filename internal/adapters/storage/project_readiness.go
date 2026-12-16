package storage

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"

	"github.com/pelletier/go-toml/v2"

	"warigari/internal/adapters/discovery"
	"warigari/internal/domain"
)

const (
	projectConfigLimit  = 64 * 1024
	projectToolLimit    = 64
	projectVersionLimit = 16
)

type ProjectEnvironment struct {
	Names   []string            `json:"requiredCredentials,omitempty"`
	State   string              `json:"state"`
	Sources []ProjectToolSource `json:"sources"`
}

type ProjectToolSource struct {
	Container string        `json:"container,omitempty"`
	Path      string        `json:"path"`
	State     string        `json:"state"`
	Tools     []ProjectTool `json:"tools"`
}

type ProjectTool struct {
	Name         string                `json:"name"`
	Versions     []string              `json:"versions"`
	Command      string                `json:"command"`
	Directive    string                `json:"directive,omitempty"`
	Action       string                `json:"action,omitempty"`
	VersionCheck *ToolVersionReadiness `json:"versionCheck,omitempty"`
}

type ToolVersionReadiness struct {
	State     string `json:"state"`
	Installed string `json:"installed,omitempty"`
}

type ToolVersionProbe func(ctx context.Context, workspaceRoot, command string) ToolVersionReadiness

type projectToolCheck struct {
	probeLock *sync.Mutex
	cache     *declarationCache
	lookup    func(string) (string, error)
	found     map[string]string
	probe     ToolVersionProbe
	versions  map[string]ToolVersionReadiness
}

// Only built-in names are checked against PATH. A command may be a shim
// and finding it cannot confirm that the requested version is installed.
var projectCommands = map[string]string{
	"bun": "bun", "cargo": "cargo", "deno": "deno", "dotnet": "dotnet",
	"go": "go", "golang": "go", "java": "java", "node": "node", "nodejs": "node",
	"npm": "npm", "pnpm": "pnpm", "python": "python", "ruby": "ruby",
	"rust": "rustc", "terraform": "terraform", "uv": "uv", "yarn": "yarn", "zig": "zig",
}

func (check projectToolCheck) command(name string) string {
	binary := projectCommands[name]
	if binary == "" {
		return "unverified"
	}
	if check.probeLock != nil {
		check.probeLock.Lock()
		defer check.probeLock.Unlock()
	}
	if state, ok := check.found[binary]; ok {
		return state
	}
	state := "missing"
	if _, err := check.lookup(binary); err == nil {
		state = "found"
	}
	check.found[binary] = state
	return state
}

func (check projectToolCheck) inspect(ctx context.Context, root *os.Root, binding *domain.Binding) *ProjectEnvironment {
	result := &ProjectEnvironment{State: "unavailable", Sources: []ProjectToolSource{}}
	if err := discovery.NoLinks(root, binding.ActualPath, true); err != nil {
		return result
	}
	relativePath := filepath.FromSlash(binding.ActualPath)
	checkout, err := root.OpenRoot(relativePath)
	if err != nil {
		return result
	}
	defer checkout.Close()
	opened, err := checkout.Stat(".")
	current, statErr := root.Lstat(relativePath)
	if err != nil || statErr != nil || !os.SameFile(opened, current) || !placementIdentityVerified(root, binding) {
		return result
	}
	result.State = "inspected"
	for _, name := range []string{".tool-versions", "mise.toml", "package.json", "go.mod", ".nvmrc", ".node-version", ".python-version", ".java-version", "pyproject.toml", "rust-toolchain.toml", environmentFile} {
		data, info, err := discovery.ReadIdentifiedFile(checkout, name, projectConfigLimit)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		source := ProjectToolSource{Path: name, State: "unavailable", Tools: []ProjectTool{}}
		if err == nil {
			check.declarations(*binding.DirectoryIdentity, info, data, &source, result)
			for i := range source.Tools {
				tool := &source.Tools[i]
				if check.probe != nil {
					status := check.version(ctx, root.Name(), *tool, source.State == "declared")
					tool.VersionCheck = &status
				}
				if tool.Directive != "" {
					tool.Action = requirementAction(*tool)
				}
			}
			if source.State == "declared" && len(source.Tools) == 0 && (name != environmentFile || len(result.Names) == 0) {
				source.State = "empty"
			}
		}
		result.Sources = append(result.Sources, source)
	}
	for _, name := range []string{".devcontainer.json", ".devcontainer/devcontainer.json", "bun.lock", "bun.lockb", "package-lock.json", "pnpm-lock.yaml", "yarn.lock"} {
		info, err := discovery.StatNoLinks(checkout, name, false)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		source := ProjectToolSource{Path: name, State: "unavailable", Tools: []ProjectTool{}}
		if err == nil {
			if info.Mode().IsRegular() {
				source.State = "present"
				if strings.HasSuffix(name, "devcontainer.json") {
					data, _, readErr := discovery.ReadIdentifiedFile(checkout, name, projectConfigLimit)
					if readErr == nil {
						source.Container = containerKind(data)
					}
				}
				if manager := lockManagers[name]; manager != "" {
					source.Tools = append(source.Tools, ProjectTool{Name: manager, Command: check.command(manager), Versions: []string{"*"}, Directive: "lockfile"})
				}
			}
		}
		result.Sources = append(result.Sources, source)
	}
	return result
}

var numericToolVersion = regexp.MustCompile(`^[0-9]{1,8}(\.[0-9]{1,8}){0,2}$`)

func (check projectToolCheck) version(ctx context.Context, root string, tool ProjectTool, complete bool) ToolVersionReadiness {
	unknown := ToolVersionReadiness{State: "review"}
	command := projectCommands[tool.Name]
	if tool.Directive != "" {
		if tool.Command == "missing" && command != "python" {
			return ToolVersionReadiness{State: "missing"}
		}
		if !complete || command == "" {
			return unknown
		}
		if _, understood := requirementMatches(tool, "1.2.3"); !understood {
			return unknown
		}
		observation := check.observeVersion(ctx, root, command)
		if observation.State == "missing" {
			return observation
		}
		if observation.State != "installed" || !numericToolVersion.MatchString(observation.Installed) {
			return unknown
		}
		state := "mismatch"
		if matches, _ := requirementMatches(tool, observation.Installed); matches {
			state = "match"
		}
		return ToolVersionReadiness{State: state, Installed: observation.Installed}
	}
	if !complete || (command != "node" && command != "go" && command != "python" && command != "java" && command != "rustc" && command != "bun") {
		return unknown
	}
	constraints := make([]string, 0, len(tool.Versions))
	for _, version := range tool.Versions {
		version = strings.TrimPrefix(strings.TrimPrefix(version, "prefix:"), "v")
		if !numericToolVersion.MatchString(version) {
			return unknown
		}
		constraints = append(constraints, version)
	}
	observation := check.observeVersion(ctx, root, command)
	if observation.State == "missing" {
		return observation
	}
	if observation.State != "installed" || !numericToolVersion.MatchString(observation.Installed) {
		return unknown
	}
	for _, version := range constraints {
		if observation.Installed == version || strings.HasPrefix(observation.Installed, version+".") {
			return ToolVersionReadiness{State: "match", Installed: observation.Installed}
		}
	}
	return ToolVersionReadiness{State: "mismatch", Installed: observation.Installed}
}

func (check projectToolCheck) observeVersion(ctx context.Context, root, command string) ToolVersionReadiness {
	if check.probeLock != nil {
		check.probeLock.Lock()
		defer check.probeLock.Unlock()
	}
	if observation, ok := check.versions[command]; ok {
		return observation
	}
	observation := check.probe(ctx, root, command)
	check.versions[command] = observation
	return observation
}

var staticToolName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]{0,63}$`)
var staticToolVersion = regexp.MustCompile(`^(?:(?:prefix:)?v?[0-9][A-Za-z0-9._+-]{0,62}|latest|lts(?:/[A-Za-z][A-Za-z0-9-]{0,47})?|system)$`)

func (check projectToolCheck) readDeclarations(source *ProjectToolSource, data []byte) {
	source.State = "declared"
	switch source.Path {
	case ".nvmrc", ".node-version", ".python-version", ".java-version", "rust-toolchain.toml", "pyproject.toml":
		check.runtimeDeclaration(source, data)
		return
	case "package.json":
		check.packageDeclarations(source, data)
		return
	case "go.mod":
		check.goDeclarations(source, data)
		return
	}
	if source.Path == ".tool-versions" {
		for line := range strings.SplitSeq(string(data), "\n") {
			value, _, _ := strings.Cut(line, "#")
			fields := strings.Fields(value)
			if len(fields) > 0 && !check.addDeclaration(source, fields[0], fields[1:]) {
				source.State = "review"
			}
		}
		return
	}

	var document map[string]any
	if err := toml.Unmarshal(data, &document); err != nil {
		source.State = "review"
		return
	}
	value, exists := document["tools"]
	if !exists {
		return
	}
	tools, ok := value.(map[string]any)
	if !ok {
		source.State = "review"
		return
	}
	keys := make([]string, 0, len(tools))
	for name := range tools {
		keys = append(keys, name)
	}
	sort.Strings(keys)
	for _, name := range keys {
		if versions, complete := miseVersions(tools[name]); !check.addDeclaration(source, name, versions) || !complete {
			source.State = "review"
		}
	}
}

func miseVersions(value any) ([]string, bool) {
	switch v := value.(type) {
	case string:
		return []string{v}, true
	case []any:
		if len(v) > projectVersionLimit {
			return nil, false
		}
		versions := make([]string, 0, len(v))
		complete := true
		for _, item := range v {
			switch entry := item.(type) {
			case string:
				versions = append(versions, entry)
			case map[string]any:
				version, ok := entry["version"].(string)
				if ok {
					versions = append(versions, version)
				}
				complete = complete && ok && len(entry) == 1
			default:
				complete = false
			}
		}
		return versions, complete
	case map[string]any:
		if version, ok := v["version"].(string); ok {
			return []string{version}, len(v) == 1
		}
	}
	return nil, false
}

func (check projectToolCheck) addDeclaration(source *ProjectToolSource, name string, versions []string) bool {
	if len(source.Tools) == projectToolLimit || !staticToolName.MatchString(name) || len(versions) == 0 || len(versions) > projectVersionLimit {
		return false
	}
	safe := make([]string, 0, len(versions))
	for _, version := range versions {
		if staticToolVersion.MatchString(version) {
			safe = append(safe, version)
		}
	}
	if len(safe) > 0 {
		source.Tools = append(source.Tools, ProjectTool{Name: name, Versions: safe, Command: check.command(name)})
	}
	return len(safe) == len(versions)
}

// Only report the declaration type. Never expose images, arguments or hooks.
func containerKind(data []byte) string {
	var config map[string]json.RawMessage
	if _, err := domain.Parse(data); err != nil || json.Unmarshal(data, &config) != nil {
		return ""
	}
	kind := ""
	for _, key := range []string{"image", "build", "dockerComposeFile"} {
		value, ok := config[key]
		if !ok {
			continue
		}
		if kind != "" {
			return ""
		}
		var parsed any
		if json.Unmarshal(value, &parsed) != nil {
			return ""
		}
		switch v := parsed.(type) {
		case string:
			if key == "build" || strings.TrimSpace(v) == "" {
				return ""
			}
		case map[string]any:
			if key != "build" {
				return ""
			}
		case []any:
			if key != "dockerComposeFile" || len(v) == 0 {
				return ""
			}
			for _, item := range v {
				if path, ok := item.(string); !ok || strings.TrimSpace(path) == "" {
					return ""
				}
			}
		default:
			return ""
		}
		kind = key
	}
	return kind
}

// Bound concurrent filesystem reads. Command discovery and version probes
// remain serialized per request and each output slot has a single writer.
func (check projectToolCheck) inspectMany(ctx context.Context, root *os.Root, bindings []*domain.Binding) []*ProjectEnvironment {
	results := make([]*ProjectEnvironment, len(bindings))
	if len(bindings) < 16 {
		for i, b := range bindings {
			if ctx.Err() != nil {
				break
			}
			results[i] = check.inspect(ctx, root, b)
		}
		return results
	}
	check.probeLock = new(sync.Mutex)
	var wg sync.WaitGroup
	jobs := make(chan int)
	for range 4 {
		wg.Go(func() {
			for i := range jobs {
				if ctx.Err() == nil {
					results[i] = check.inspect(ctx, root, bindings[i])
				}
			}
		})
	}
	for i := range bindings {
		if ctx.Err() != nil {
			break
		}
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	return results
}
