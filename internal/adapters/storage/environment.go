package storage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"warigari/internal/adapters/fileops"
	"warigari/internal/domain"
)

type EnvironmentOptions struct {
	Profiles []string         `json:"-"`
	IDs      []string         `json:"repositoryIds"`
	Names    []string         `json:"credentialNames"`
	Profile  string           `json:"profileId"`
	Manifest *RestoreManifest `json:"manifest"`
	Versions []string         `json:"versions"`
	Review   string           `json:"review"`
}

type EnvironmentReport struct {
	Readiness   Readiness           `json:"readiness"`
	Groups      []RuntimeGroup      `json:"groups"`
	Checks      []EnvironmentCheck  `json:"checks"`
	Ready       int                 `json:"ready"`
	Actions     []EnvironmentAction `json:"actions"`
	Review      string              `json:"review,omitempty"`
	Manager     string              `json:"manager,omitempty"`
	Destination string              `json:"destination,omitempty"`
}

type EnvironmentCheck struct {
	ID       string   `json:"repositoryId"`
	State    string   `json:"state"`
	Expected string   `json:"expected,omitempty"`
	Head     string   `json:"head,omitempty"`
	Dirty    *bool    `json:"dirty,omitempty"`
	Issues   []string `json:"issues"`
}

type EnvironmentAction struct {
	Tool       string `json:"tool"`
	Version    string `json:"version,omitempty"`
	State      string `json:"state"`
	Executable string `json:"executable,omitempty"`
}

type EnvironmentTools struct {
	Available map[string]string
	Lookup    func(string) (string, error)
	Probe     ToolVersionProbe
	Manager   func(string) string
	Managed   func(ctx context.Context, root, destination, tool, version string) string
	Install   func(ctx context.Context, manager, destination, tool, version string) error
}

func (s *Store) Environment(ctx context.Context, workspaceID string, opts EnvironmentOptions, tools EnvironmentTools) (EnvironmentReport, error) {
	var report EnvironmentReport
	view, _, err := s.loadRestoreReview(ctx, workspaceID, "")
	if err != nil {
		return report, err
	}
	workspace, local := view.Snapshot.Find(workspaceID)
	ids, expected, err := s.environmentSelection(ctx, workspaceID, view.Snapshot.Catalog, opts)
	if err != nil {
		return report, err
	}
	readiness, err := s.WorkspaceReadinessWithVersions(ctx, workspaceID, ids, opts.Names, tools.Available, tools.Lookup, tools.Probe)
	if err != nil {
		return report, err
	}
	if len(readiness.Projects) == 0 {
		return report, domain.Fail("INVALID_ARGUMENT", "Select projects or save a restore selection first.")
	}
	report.Readiness = readiness
	report.Groups = RuntimeGroups(readiness.Projects)
	report.Actions = []EnvironmentAction{}
	report.Destination = filepath.Join(s.Directory, "runtimes")
	if tools.Manager != nil {
		report.Manager = tools.Manager(local.Root)
	}
	if err := report.planTools(ctx, local.Root, opts.Versions, tools); err != nil {
		return report, err
	}
	if err := s.checkEnvironmentProjects(ctx, workspace, local, expected, opts.Names, &report); err != nil {
		return report, err
	}
	latest, _, err := s.loadRestoreReview(ctx, workspaceID, "")
	if err != nil {
		return report, err
	}
	if domain.Hash(view.Digest) != domain.Hash(latest.Digest) {
		return report, domain.Fail("PLAN_STALE", "The workspace changed during verification.")
	}
	report.Review = domain.Hash([]any{view.Digest, report})
	return report, nil
}

func (s *Store) environmentSelection(ctx context.Context, workspaceID string, catalog domain.Catalog, opts EnvironmentOptions) ([]string, map[string]string, error) {
	expected := map[string]string{}
	if len(opts.Profiles) > 0 {
		for _, profile := range opts.Profiles {
			ids, pins, err := s.environmentSelection(ctx, workspaceID, catalog, EnvironmentOptions{Profile: profile})
			if err != nil {
				return nil, nil, err
			}
			opts.IDs = append(opts.IDs, ids...)
			for id, pin := range pins {
				expected[id] = pin
			}
		}
		return opts.IDs, expected, nil
	}
	if opts.Profile == "" && opts.Manifest == nil {
		return opts.IDs, expected, nil
	}
	if len(opts.IDs) > 0 || opts.Profile != "" && opts.Manifest != nil {
		return nil, nil, domain.Fail("INVALID_ARGUMENT", "Choose one profile, manifest or project selection.")
	}
	if opts.Manifest != nil {
		rows, err := s.ReviewPinnedRestore(ctx, workspaceID, *opts.Manifest)
		if err != nil {
			return nil, nil, err
		}
		for _, row := range rows {
			if row.RepositoryID == "" || row.Action == "identity-conflict" || row.Action == "missing-entry" || !restoreCommit.MatchString(row.Revision) {
				return nil, nil, domain.Fail("PLAN_STALE", "Use a manifest with matching placements and full commits.")
			}
			expected[row.RepositoryID] = row.Revision
			opts.IDs = append(opts.IDs, row.RepositoryID)
		}
	} else {
		placements := profilePlacements(catalog)
		for _, p := range catalog.Profiles {
			if p.ID != opts.Profile {
				continue
			}
			for _, pin := range p.Current().Entries {
				placement := placements[pin.PlacementID]
				if _, ok := profileRemote(placement, pin); !ok {
					return nil, nil, domain.Fail("PLAN_STALE", "The profile source changed. Review the profile again.")
				}
				if placement.Workspace == workspaceID {
					opts.IDs = append(opts.IDs, pin.PlacementID)
					expected[pin.PlacementID] = pin.Commit
				}
			}
		}
	}
	if len(opts.IDs) == 0 {
		return nil, nil, domain.Fail("RESOURCE_NOT_FOUND", "No matching pins in this workspace.")
	}
	return opts.IDs, expected, nil
}

func (s *Store) checkEnvironmentProjects(ctx context.Context, workspace *domain.Workspace, local *domain.LocalWorkspace, expected map[string]string, required []string, report *EnvironmentReport) error {
	readiness := report.Readiness
	paths := domain.WorkspacePaths(*workspace)
	repos := map[string]domain.Repository{}
	for _, repo := range workspace.Repositories {
		repos[repo.ID] = repo
	}
	bindings := bindingsByID(local)
	root, _ := os.OpenRoot(local.Root)
	if root != nil {
		defer root.Close()
	}
	data, err := os.OpenRoot(s.Directory)
	if err != nil {
		return err
	}
	defer data.Close()
	checks := make([]EnvironmentCheck, len(readiness.Projects))
	runProbeBatch(ctx, len(checks), func(i int) {
		row := readiness.Projects[i]
		check := EnvironmentCheck{ID: row.ID, State: "review", Expected: expected[row.ID], Issues: []string{}}
		b := bindings[row.ID]
		if root == nil || row.State != "ready" || b == nil {
			check.Issues = append(check.Issues, "checkout")
		} else {
			if b.ActualPath != paths[row.ID] {
				check.Issues = append(check.Issues, "path")
			}
			identity, err := fileops.ID(root, b.ActualPath)
			gitlab, resolveErr := gitLabForRepository(data, repos[row.ID])
			if err != nil || resolveErr != nil || !matchesNativeDirectoryIdentity(b, identity) {
				check.Issues = append(check.Issues, "identity")
			} else {
				status, _ := s.gitSafeWithConfigCache(ctx, root, GitTarget{Path: b.ActualPath, Identity: identity, Repository: repos[row.ID], GitLab: gitlab}, &s.restoreGitConfig)
				check.Head = status.Head
				if check.Head == "" {
					check.Issues = append(check.Issues, "git")
				} else {
					check.Dirty = &status.Dirty
				}
				if check.Expected != "" && check.Head != check.Expected {
					check.Issues = append(check.Issues, "commit")
				}
			}
		}
		if !report.toolsReady(row) {
			check.Issues = append(check.Issues, "runtime")
		}
		for _, credential := range readiness.Credentials {
			if credential.State != "available" && (slices.Contains(required, credential.Name) || row.Environment != nil && slices.Contains(row.Environment.Names, credential.Name)) {
				check.Issues = append(check.Issues, "credential")
				break
			}
		}
		if len(check.Issues) == 0 {
			check.State = "ready"
		}
		checks[i] = check
	})
	for i := range checks {
		if checks[i].ID == "" {
			report.Checks = checks[:i]
			return domain.Fail("CANCELLED", "Environment checks cancelled.")
		}
		if checks[i].State == "ready" {
			report.Ready++
		}
	}
	report.Checks = checks
	return nil
}

func (r *EnvironmentReport) projectAction(id, tool string) EnvironmentAction {
	for i, g := range r.Groups {
		if g.Tool == tool && slices.Contains(g.Projects, id) {
			return r.Actions[i]
		}
	}
	return EnvironmentAction{}
}

func (r *EnvironmentReport) toolsReady(row ProjectReadiness) bool {
	if row.Environment == nil || row.Environment.State != "inspected" {
		return false
	}
	for _, source := range row.Environment.Sources {
		if source.State == "unavailable" || source.State == "review" {
			return false
		}
		for _, tool := range source.Tools {
			action := r.projectAction(row.ID, projectCommands[tool.Name])
			if action.State == "conflict" || action.Version != "" && action.State != "managed" && action.State != "available" {
				return false
			}
			if tool.Directive == "lockfile" && tool.Command == "found" {
				continue
			}
			if tool.VersionCheck != nil && tool.VersionCheck.State == "match" {
				continue
			}
			if action.State != "managed" {
				return false
			}
		}
	}
	return true
}

func (r *EnvironmentReport) planTools(ctx context.Context, root string, versions []string, tools EnvironmentTools) error {
	choices := map[string]string{}
	for _, v := range versions {
		name, version, _ := strings.Cut(v, "@")
		if !exactVersion(version) || choices[name] != "" {
			return domain.Fail("INVALID_ARGUMENT", "Choose one exact numeric version per tool.")
		}
		choices[name] = version
	}
	used := map[string]bool{}
	for _, group := range r.Groups {
		action := EnvironmentAction{Tool: group.Tool, State: "manual"}
		version := choices[group.Tool]
		if version != "" {
			used[group.Tool] = true
		}
		if group.State != "compatible" || !slices.Contains([]string{"node", "python", "go", "bun"}, group.Tool) {
			if version != "" {
				return domain.Fail("INVALID_ARGUMENT", "Choose a compatible supported runtime.")
			}
		} else {
			if version == "" {
				for _, spec := range group.Requirements {
					if exactVersion(spec) {
						version = spec
						break
					}
				}
			}
			if version == "" && tools.Managed != nil && !r.matchesInstalled(group, "") {
				// Find a previously approved runtime for range-only requirements.
				inventory := filepath.Join(r.Destination, "installs", group.Tool)
				// Windows can report a regular file as an empty directory listing.
				info, err := os.Stat(inventory)
				var entries []os.DirEntry
				if err == nil && info.IsDir() {
					entries, err = os.ReadDir(inventory)
				}
				if (info != nil && !info.IsDir()) || (err != nil && !errors.Is(err, os.ErrNotExist)) {
					return domain.Fail("IO_FAILED", "Could not list managed "+group.Tool+" versions. Check the runtime installation directory and its permissions, then retry.")
				}
				var best [3]int
				for _, entry := range entries {
					candidate := entry.Name()
					if !entry.IsDir() || !exactVersion(candidate) || !satisfiesGroup(group, candidate) {
						continue
					}
					parts := versionParts(candidate)
					if version == "" || slices.Compare(parts[:], best[:]) > 0 {
						if path := tools.Managed(ctx, root, r.Destination, group.Tool, candidate); path != "" {
							best, version, action.Executable = parts, candidate, path
						}
					}
				}
			}
			if version != "" {
				if !satisfiesGroup(group, version) {
					return domain.Fail("INVALID_ARGUMENT", "The selected version does not satisfy all project requirements.")
				}
				action.Version = version
				if tools.Managed != nil && action.Executable == "" {
					action.Executable = tools.Managed(ctx, root, r.Destination, group.Tool, version)
				}
				if action.Executable != "" {
					action.State = "managed"
				} else if r.Manager != "" {
					action.State = "install"
				}
			}
		}
		if group.State == "conflict" {
			action.State = "conflict"
		}
		if action.State != "managed" && group.State == "compatible" && r.matchesInstalled(group, action.Version) {
			action.State = "available"
		}
		r.Actions = append(r.Actions, action)
	}
	if len(choices) != len(used) {
		return domain.Fail("INVALID_ARGUMENT", "Choose only tools declared by the selection.")
	}
	return nil
}

func satisfiesGroup(group RuntimeGroup, version string) bool {
	for _, spec := range group.Requirements {
		if matches, _ := engineMatches(version, spec); !matches {
			return false
		}
	}
	return true
}

func exactVersion(value string) bool {
	return engineVersion.MatchString(value) && strings.Count(value, ".") == 2
}

func (r *EnvironmentReport) matchesInstalled(group RuntimeGroup, version string) bool {
	command := group.Tool
	matched := false
	for _, row := range r.Readiness.Projects {
		if row.Environment == nil || !slices.Contains(group.Projects, row.ID) {
			continue
		}
		for _, source := range row.Environment.Sources {
			for _, tool := range source.Tools {
				if projectCommands[tool.Name] != command {
					continue
				}
				if tool.Directive == "lockfile" && tool.Command == "found" {
					// A lockfile proves presence only. An exact version needs a separate probe.
					if version == "" {
						matched = true
					}
					continue
				}
				if tool.VersionCheck == nil || tool.VersionCheck.State != "match" || version != "" && tool.VersionCheck.Installed != version {
					return false
				}
				matched = true
			}
		}
	}
	return matched
}

func (s *Store) ApplyEnvironment(ctx context.Context, ws string, opts EnvironmentOptions, tools EnvironmentTools) (EnvironmentReport, error) {
	var report EnvironmentReport
	err := s.withStoreLock(ctx, true, ".environment-lock", func(root *os.Root) error {
		fresh, err := s.Environment(ctx, ws, opts, tools)
		if err != nil {
			return err
		}
		if fresh.Review != opts.Review {
			return domain.Fail("PLAN_STALE", "Review the updated environment plan before installing.")
		}
		if !slices.ContainsFunc(fresh.Actions, func(a EnvironmentAction) bool { return a.State == "install" }) {
			return domain.Fail("PLAN_BLOCKED", "There are no supported pending installations.")
		}
		if err := directory(root, "runtimes"); err != nil {
			return err
		}
		pending := map[string]string{}
		failed := map[string]string{}
		for _, a := range fresh.Actions {
			if a.State != "install" {
				continue
			}
			key := a.Tool + "@" + a.Version
			if _, ok := pending[key]; ok {
				continue
			}
			pending[key] = a.Version
			if err := tools.Install(ctx, fresh.Manager, fresh.Destination, a.Tool, a.Version); err != nil {
				var fault *domain.Fault
				switch {
				case errors.Is(err, context.DeadlineExceeded):
					failed[key] = "mise timed out"
				case errors.As(err, &fault):
					failed[key] = fault.Message
				default:
					failed[key] = "mise installation failed"
				}
			}
			if ctx.Err() != nil {
				return domain.Fail("CANCELLED", "Installation cancelled. Inspect installed versions before retrying.")
			}
		}
		report, err = s.Environment(ctx, ws, opts, tools)
		if err != nil {
			return err
		}
		var reasons []string
		for i, a := range report.Actions {
			key := a.Tool + "@" + a.Version
			version, approved := pending[key]
			if approved && version == a.Version {
				delete(pending, key)
			}
			reason := failed[key]
			if a.State == "install" || reason != "" || (approved && a.State != "managed" && a.State != "available") {
				report.Actions[i].State = "failed"
				if reason == "" {
					reason = "version verification failed"
				}
				reasons = append(reasons, a.Tool+"@"+a.Version+": "+reason)
			}
		}
		report.Review = ""
		if len(pending) != 0 {
			return domain.Fail("PLAN_STALE", "Installation targets changed during verification. Review the environment again.")
		}
		if len(reasons) > 0 {
			return domain.Fail("PARTIAL_FAILURE", strings.Join(reasons, "; ")+". Inspect the report and review remaining tools.")
		}
		return nil
	})
	return report, err
}
