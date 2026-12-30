// Package discovery inspects existing roots without changing discovered files.
package discovery

import (
	"context"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"
	"warigari/internal/domain"
)

var DefaultExclusions = []string{".git", "node_modules", "vendor", ".venv", "venv", "__pycache__", ".cache", ".svelte-kit", ".next", ".nuxt", "dist", "build", "target", ".warigari"}

type Limits struct {
	Entries     int `json:"entries"`
	Candidates  int `json:"candidates"`
	Diagnostics int `json:"diagnostics"`
	Depth       int `json:"depth"`
	Seconds     int `json:"seconds"`
}

var DefaultLimits = Limits{20000, 1000, 1000, 64, 30}

type Diagnostic struct {
	Path    string `json:"path"`
	Code    string `json:"code"`
	Message string `json:"message"`
}
type Policy struct {
	Disabled     []string `json:"defaultExclusionsDisabled"`
	Patterns     []string `json:"ignorePatterns"`
	Exclude      []string `json:"exclude"`
	IgnoreDigest string   `json:"ignoreDigest"`
}
type Checkout struct {
	Branch *string `json:"branch"`
	Dirty  *bool   `json:"dirty"`
}

type GitHubRemote struct {
	Name       string        `json:"name"`
	Repository domain.GitHub `json:"repository"`
}

type GitLabRemote struct {
	Name    string `json:"name"`
	Project string `json:"project"`
}

type Candidate struct {
	GitLab            string         `json:"gitLabProject,omitempty"`
	GitLabRemotes     []GitLabRemote `json:"gitLabRemotes,omitempty"`
	Checkout          *Checkout      `json:"checkout,omitempty"`
	ID                string         `json:"id"`
	Path              string         `json:"relativePath"`
	Parent            string         `json:"parentPath"`
	Kind              string         `json:"kind"`
	Structure         string         `json:"structure"`
	GitHub            *domain.GitHub `json:"github"`
	GitHubRemotes     []GitHubRemote `json:"githubRemotes,omitempty"`
	EntityID          string         `json:"entityId"`
	ExistingID        *string        `json:"existingEntityId"`
	Registerable      bool           `json:"registerable"`
	Evidence          string         `json:"evidence"`
	DirectoryIdentity string         `json:"directoryIdentity,omitempty"`
	Diagnostics       []Diagnostic   `json:"diagnostics"`
}

// Remote choices are valid only when ambiguity is the sole blocking diagnostic.
func (c Candidate) hasRemoteChoices() bool {
	return c.Kind == "repository" && c.Structure == "ambiguous-remotes" && len(c.Diagnostics) == 1 &&
		c.Diagnostics[0].Code == "BINDING_AMBIGUOUS"
}

func (c Candidate) RemoteChoices() []GitHubRemote {
	if !c.hasRemoteChoices() {
		return nil
	}
	return c.GitHubRemotes
}

func (c Candidate) GitLabChoices() []GitLabRemote {
	if !c.hasRemoteChoices() {
		return nil
	}
	return c.GitLabRemotes
}

func (c Candidate) SelectGitLabRemote(name string) string {
	for _, remote := range c.GitLabChoices() {
		if remote.Name == name {
			return remote.Project
		}
	}
	return ""
}

func (c Candidate) MatchesGitLab(project string) bool {
	if project == "" {
		return false
	}
	if c.Registerable {
		return project == c.GitLab
	}
	for _, choice := range c.GitLabChoices() {
		if choice.Project == project {
			return true
		}
	}
	return false
}

func (c Candidate) SelectGitHubRemote(name string) *domain.GitHub {
	for _, remote := range c.RemoteChoices() {
		if remote.Name == name {
			return &remote.Repository
		}
	}
	return nil
}

func (c Candidate) MatchesGitHub(remote *domain.GitHub) bool {
	if c.Registerable {
		return domain.SameGitHub(c.GitHub, remote)
	}
	if remote == nil {
		// GitLab-only checkouts could be registered as local-only before
		// discovery exposed the choice between distinct GitLab identities.
		return len(c.GitLabChoices()) > 0 && len(c.GitHubRemotes) == 0
	}
	for _, choice := range c.RemoteChoices() {
		if domain.SameGitHub(&choice.Repository, remote) {
			return true
		}
	}
	return false
}

type Report struct {
	Format          string       `json:"format"`
	Version         int          `json:"schemaVersion"`
	ID              string       `json:"id"`
	DeviceID        string       `json:"deviceId"`
	WorkspaceID     string       `json:"workspaceId"`
	CatalogRevision string       `json:"catalogRevision"`
	LocalRevision   string       `json:"localStateRevision"`
	RootEvidence    string       `json:"rootEvidence"`
	CreatedAt       string       `json:"createdAt"`
	Complete        bool         `json:"complete"`
	Visited         int          `json:"visitedEntries"`
	Omitted         int          `json:"omittedDiagnostics"`
	Limits          Limits       `json:"limits"`
	Policy          Policy       `json:"policy"`
	Candidates      []Candidate  `json:"candidates"`
	Diagnostics     []Diagnostic `json:"diagnostics"`
}
type GitLabResolver func(domain.Repository) (string, error)

type Options struct {
	ResolveGitLab                             GitLabResolver `json:"-"`
	Exclude, IncludeDefaults, ExcludeDefaults []string
	RepositoryID                              string
}

// ReadFile refuses links in every component and bounds private metadata reads.
func ReadFile(root *os.Root, name string, limit int64) ([]byte, error) {
	data, _, err := ReadIdentifiedFile(root, name, limit)
	return data, err
}

// ReadIdentifiedFile returns the identity of the same handle used to read the bytes.
func ReadIdentifiedFile(root *os.Root, name string, limit int64) ([]byte, os.FileInfo, error) {
	info, err := StatNoLinks(root, name, false)
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, nil, domain.Fail("IO_FAILED", "The metadata file is not a bounded regular file.")
	}
	f, err := root.Open(filepath.FromSlash(name))
	if err != nil {
		return nil, nil, err
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) {
		return nil, nil, domain.Fail("IO_FAILED", "Metadata changed while opening it.")
	}
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, nil, domain.Fail("IO_FAILED", "Metadata exceeds its read limit.")
	}
	return data, actual, nil
}
func NoLinks(root *os.Root, name string, directory bool) error {
	_, err := StatNoLinks(root, name, directory)
	return err
}

// StatNoLinks checks each component and returns the final observation.
func StatNoLinks(root *os.Root, name string, directory bool) (os.FileInfo, error) {
	if name == "." {
		return root.Stat(".")
	}
	if path.Clean(name) != name || !filepath.IsLocal(filepath.FromSlash(name)) {
		return nil, domain.Fail("PATH_INVALID", "A discovered path must remain inside the root.")
	}
	parts := strings.Split(name, "/")
	for i := range parts {
		p := filepath.FromSlash(strings.Join(parts[:i+1], "/"))
		info, err := root.Lstat(p)
		if err != nil {
			return nil, err
		}
		if info.Mode()&os.ModeSymlink != 0 || ((i < len(parts)-1 || directory) && !info.IsDir()) {
			return nil, domain.Fail("PATH_INVALID", "Linked or non-directory ancestors are not traversed.")
		}
		if i == len(parts)-1 {
			return info, nil
		}
	}
	return nil, os.ErrInvalid
}
func PolicyFor(root *os.Root, configured domain.Scan, options Options) (Policy, error) {
	disabled := map[string]bool{}
	allowed := map[string]bool{}
	for _, name := range DefaultExclusions {
		if name != ".git" && name != ".warigari" {
			allowed[name] = true
		}
	}
	for _, name := range configured.Disabled {
		disabled[name] = true
	}
	for _, name := range options.IncludeDefaults {
		if !allowed[name] {
			return Policy{}, domain.Fail("INVALID_ARGUMENT", "Only configurable default exclusions may be included.")
		}
		disabled[name] = true
	}
	for _, name := range options.ExcludeDefaults {
		if !allowed[name] {
			return Policy{}, domain.Fail("INVALID_ARGUMENT", "Only configurable default exclusions may be restored.")
		}
		for _, included := range options.IncludeDefaults {
			if included == name {
				return Policy{}, domain.Fail("INVALID_ARGUMENT", "A default cannot be both included and excluded.")
			}
		}
		delete(disabled, name)
	}
	policy := Policy{Disabled: []string{}, Patterns: append([]string{}, configured.Patterns...), Exclude: append([]string{}, options.Exclude...), IgnoreDigest: domain.Hash(nil)}
	for name := range disabled {
		policy.Disabled = append(policy.Disabled, name)
	}
	sort.Strings(policy.Disabled)
	data, err := ReadFile(root, ".warigariignore", 65536)
	if err == nil {
		if !utf8.Valid(data) || strings.ContainsRune(string(data), 0) {
			return policy, domain.Fail("PATH_INVALID", "The root ignore file must be bounded UTF-8 text.")
		}
		policy.IgnoreDigest = domain.Digest(data)
		patterns := strings.TrimPrefix(string(data), "\ufeff")
		policy.Patterns = strings.Split(strings.ReplaceAll(patterns, "\r\n", "\n"), "\n")
		lines := []string{}
		for _, line := range policy.Patterns {
			if line != "" && !strings.HasPrefix(line, "#") {
				lines = append(lines, line)
			}
		}
		policy.Patterns = lines
	} else if !errors.Is(err, os.ErrNotExist) {
		return policy, domain.Fail("IO_FAILED", "The root ignore file is unreadable or linked. No incomplete ignore policy will be used.")
	}
	if len(policy.Patterns)+len(policy.Exclude) > 1000 {
		return policy, domain.Fail("INVALID_ARGUMENT", "At most 1,000 ignore patterns may be used.")
	}
	for _, pattern := range append(append([]string{}, policy.Patterns...), policy.Exclude...) {
		if len(pattern) > 2048 || !utf8.ValidString(pattern) || strings.ContainsAny(pattern, "\x00\r\n") {
			return policy, domain.Fail("INVALID_ARGUMENT", "An ignore pattern is invalid or too long.")
		}
	}
	return policy, nil
}

func Scan(ctx context.Context, rootPath string, workspace domain.Workspace, local domain.LocalWorkspace, options Options, limits Limits) (Report, error) {
	report, err := scanWorkspace(ctx, rootPath, workspace, local, options, limits, nil, nil)
	if err != nil || options.RepositoryID != "" {
		return report, err
	}
	// Registration includes every ancestor. Path order puts parents first,
	// after sibling collisions and other local diagnostics have been resolved.
	blocked := make(map[string]bool)
	for i := range report.Candidates {
		c := &report.Candidates[i]
		if blocked[c.Parent] {
			c.Registerable = false
			c.Diagnostics = append(c.Diagnostics, Diagnostic{c.Path, "USER_SELECTION_REQUIRED", "A required parent folder is blocked from registration."})
		}
		if c.Kind == "category" && !c.Registerable {
			blocked[c.Path] = true
		}
	}
	return report, nil
}

// ScanRestore prioritizes the selected paths and retains the full discovery
// rules and limits when looking for additional matching checkouts.
func ScanRestore(ctx context.Context, rootPath string, workspace domain.Workspace, local domain.LocalWorkspace, preferred []string, cache *GitConfigCache) (Report, error) {
	prefixes := map[string]bool{}
	for _, relative := range preferred {
		for folder := relative; folder != "." && folder != "/"; folder = path.Dir(folder) {
			prefixes[folder] = true
		}
	}
	return scanWorkspace(ctx, rootPath, workspace, local, Options{}, DefaultLimits, prefixes, cache)
}

func scanWorkspace(ctx context.Context, rootPath string, workspace domain.Workspace, local domain.LocalWorkspace, options Options, limits Limits,
	preferred map[string]bool, cache *GitConfigCache) (Report, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(limits.Seconds)*time.Second)
	defer cancel()
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		return Report{}, domain.Fail("IO_FAILED", "The workspace root cannot be opened.")
	}
	defer root.Close()
	policy, err := PolicyFor(root, workspace.Scan, options)
	if err != nil {
		return Report{}, err
	}
	rules := compileRules(policy)
	report := Report{Format: "warigari.scan", Version: 1, ID: domain.ID("scan"), WorkspaceID: workspace.ID, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano), Complete: true, Limits: limits, Policy: policy, Candidates: []Candidate{}, Diagnostics: []Diagnostic{}}
	add := func(p, code, message string, incomplete bool) {
		if incomplete {
			report.Complete = false
		}
		if len(report.Diagnostics) < limits.Diagnostics {
			report.Diagnostics = append(report.Diagnostics, Diagnostic{p, code, message})
		} else {
			report.Omitted++
		}
	}
	observation, err := observe(ctx, root, ".", cache, preferred != nil)
	if err != nil {
		return report, err
	}
	if observation.Kind == "repository" {
		return report, domain.Fail("SCAN_ROOT_IS_REPOSITORY", "The workspace root is itself a Git repository. Choose its parent or a different workspace root.")
	}
	bindingsByPath := make(map[string][]*domain.Binding, len(local.Bindings))
	for i := range local.Bindings {
		b := &local.Bindings[i]
		bindingsByPath[b.ActualPath] = append(bindingsByPath[b.ActualPath], b)
	}
	compatibility := NewBindingCompatibility(workspace, local.TargetRevision, options.ResolveGitLab)
	type item struct {
		p     string
		depth int
	}
	queue := []item{{".", 0}}
	for len(queue) > 0 {
		if ctx.Err() != nil {
			if errors.Is(ctx.Err(), context.Canceled) {
				return report, domain.Fail("CANCELLED", "Discovery was cancelled.")
			}
			add(".", "SCAN_INCOMPLETE", "Discovery reached its time limit.", true)
			break
		}
		current := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		if err := NoLinks(root, current.p, true); err != nil {
			add(current.p, "IO_FAILED", "A directory is unreadable, changed, or linked.", true)
			continue
		}
		f, err := root.Open(filepath.FromSlash(current.p))
		if err != nil {
			add(current.p, "ACCESS_DENIED", "A directory could not be read.", true)
			continue
		}
		entries := []os.DirEntry{}
		readErr := error(nil)
		remaining := limits.Entries - report.Visited
		// An extra directory entry distinguishes a full budget from a truncated listing.
		for len(entries) <= remaining {
			size := min(128, remaining+1-len(entries))
			batch, e := f.ReadDir(size)
			entries = append(entries, batch...)
			if e != nil {
				if !errors.Is(e, io.EOF) {
					readErr = e
				}
				break
			}
		}
		_ = f.Close()
		truncated := len(entries) > remaining
		if truncated {
			entries = entries[:remaining]
		}
		sort.Slice(entries, func(i, j int) bool {
			left, right := entries[i].Name(), entries[j].Name()
			if preferred != nil {
				a, b := preferred[path.Join(current.p, left)], preferred[path.Join(current.p, right)]
				if a != b {
					return a
				}
			}
			return left < right
		})
		var priority []item
		if readErr != nil {
			add(current.p, "ACCESS_DENIED", "Directory enumeration was incomplete.", true)
		}
		for _, entry := range entries {
			if ctx.Err() != nil {
				if errors.Is(ctx.Err(), context.Canceled) {
					return report, domain.Fail("CANCELLED", "Discovery was cancelled.")
				}
				add(current.p, "SCAN_INCOMPLETE", "Discovery reached its time limit.", true)
				queue = nil
				break
			}
			report.Visited++
			relative := path.Join(current.p, entry.Name())
			if !utf8.ValidString(relative) {
				add(current.p, "PATH_INVALID", "A directory entry has invalid UTF-8 and cannot be represented portably.", true)
				continue
			}
			info, e := root.Lstat(filepath.FromSlash(relative))
			if e != nil {
				add(relative, "IO_FAILED", "An entry changed or could not be inspected.", true)
				continue
			}
			if info.Mode()&os.ModeSymlink != 0 {
				add(relative, "GIT_STRUCTURE_UNSUPPORTED", "A symbolic link or junction was skipped.", false)
				continue
			}
			if !info.IsDir() {
				continue
			}
			if excluded(policy, rules, relative) {
				add(relative, "SCAN_EXCLUDED", "Excluded by the discovery policy.", false)
				continue
			}
			if len(report.Candidates) >= limits.Candidates {
				add(relative, "SCAN_INCOMPLETE", "Discovery reached its candidate limit.", true)
				priority = nil
				queue = nil
				break
			}
			observed, e := observe(ctx, root, relative, cache, preferred != nil && len(bindingsByPath[relative]) == 0)
			if e != nil {
				add(relative, "IO_FAILED", "The directory could not be inspected safely.", true)
				continue
			}
			observed.ID = "candidate_" + strings.TrimPrefix(domain.Digest([]byte(relative)), "sha256:")
			observed.Path = relative
			observed.Parent = path.Dir(relative)
			observed.EntityID = domain.ID(map[string]string{"category": "cat", "repository": "repo"}[observed.Kind])
			for _, binding := range bindingsByPath[relative] {
				if observed.ExistingID != nil || binding.Orphaned || binding.Kind != observed.Kind {
					observed.Registerable = false
					observed.Diagnostics = append(observed.Diagnostics, Diagnostic{relative, "BINDING_AMBIGUOUS", "The existing binding needs explicit reconciliation."})
				}
				id := binding.EntityID
				observed.ExistingID = &id
				observed.EntityID = id
				if err := compatibility.Check(observed, *binding); err != nil {
					observed.Registerable = false
					observed.Diagnostics = append(observed.Diagnostics, Diagnostic{relative, "BINDING_AMBIGUOUS", "The bound identity or desired placement needs explicit reconciliation."})
				}
			}
			if err := domain.PortableName(entry.Name()); err != nil {
				observed.Registerable = false
				observed.Diagnostics = append(observed.Diagnostics, Diagnostic{relative, "PATH_INVALID", "This existing name is not portable; rename/reconciliation is required before registration."})
			}
			for _, diagnostic := range observed.Diagnostics {
				if diagnostic.Code == "IO_FAILED" || diagnostic.Code == "GIT_FAILED" || diagnostic.Code == "PATH_INVALID" || diagnostic.Code == "DEPENDENCY_MISSING" {
					report.Complete = false
				}
			}
			report.Candidates = append(report.Candidates, observed)
			if observed.Kind == "category" {
				if current.depth+1 >= limits.Depth {
					add(relative, "SCAN_INCOMPLETE", "Discovery reached its depth limit.", true)
				} else if preferred[relative] {
					priority = append(priority, item{relative, current.depth + 1})
				} else {
					queue = append(queue, item{relative, current.depth + 1})
				}
			}
		}
		if ctx.Err() == nil {
			queue = append(queue, priority...)
		}
		if truncated {
			add(current.p, "SCAN_INCOMPLETE", "Discovery reached its entry limit.", true)
			break
		}
	}
	groups := map[string][]int{}
	for i, c := range report.Candidates {
		key := c.Parent + "/" + domain.Fold(path.Base(c.Path))
		groups[key] = append(groups[key], i)
	}
	for _, indices := range groups {
		if len(indices) < 2 {
			continue
		}
		report.Complete = false
		for _, i := range indices {
			c := &report.Candidates[i]
			c.Registerable = false
			c.Diagnostics = append(c.Diagnostics, Diagnostic{c.Path, "NAME_CONFLICT", "Sibling names collide under portable Unicode case folding."})
		}
	}
	sort.Slice(report.Candidates, func(i, j int) bool { return report.Candidates[i].Path < report.Candidates[j].Path })
	return report, nil
}

// BindingCompatibility indexes the placement and identity evidence for a catalog revision.
type BindingCompatibility struct {
	desiredPaths   map[string]string
	repositories   map[string]domain.Repository
	resolveGitLab  GitLabResolver
	targetRevision *string
}

func NewBindingCompatibility(workspace domain.Workspace, targetRevision *string, resolve GitLabResolver) BindingCompatibility {
	repos := make(map[string]domain.Repository, len(workspace.Repositories))
	for _, repository := range workspace.Repositories {
		repos[repository.ID] = repository
	}
	return BindingCompatibility{
		desiredPaths: domain.WorkspacePaths(workspace), repositories: repos, resolveGitLab: resolve, targetRevision: targetRevision,
	}
}

func (v BindingCompatibility) Check(c Candidate, b domain.Binding) error {
	if (b.DirectoryIdentity != nil && *b.DirectoryIdentity != c.DirectoryIdentity) ||
		b.Orphaned || b.Kind != c.Kind || v.desiredPaths[b.EntityID] != c.Path ||
		b.AppliedRevision == nil || v.targetRevision == nil || *b.AppliedRevision != *v.targetRevision {
		return domain.Fail("BINDING_AMBIGUOUS", "The existing folder binding requires explicit reconciliation.")
	}
	if repo, exists := v.repositories[b.EntityID]; c.Kind == "repository" && exists {
		matches := c.MatchesGitHub(repo.GitHub)
		if repo.GitHub == nil {
			var project string
			if v.resolveGitLab != nil {
				var err error
				project, err = v.resolveGitLab(repo)
				if err != nil {
					return err
				}
			} else if repo.Source != nil && repo.Source.Origin != nil && repo.Source.Origin.Provider == "gitlab" {
				project = repo.Source.Origin.Project
			}
			if project != "" {
				matches = c.MatchesGitLab(project)
			}
		}
		if !matches {
			return domain.Fail("BINDING_AMBIGUOUS", "The bound repository remote identity changed.")
		}
	}
	return nil
}
