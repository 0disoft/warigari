package storage

import (
	"context"
	"os"
	"strings"
	"sync"

	"warigari/internal/adapters/fileops"
	"warigari/internal/adapters/gitremote"
	"warigari/internal/domain"
)

type RehearsalOptions struct {
	Root            string   `json:"root,omitempty"`
	RepositoryIDs   []string `json:"repositoryIds,omitempty"`
	CredentialNames []string `json:"credentialNames,omitempty"`
	AllBatches      bool     `json:"allBatches,omitempty"`
	RemoteCursor    string   `json:"remoteCursor,omitempty"`
	CheckRemotes    bool     `json:"checkRemotes,omitempty"`
	Transport       string   `json:"transport,omitempty"`
}

type Rehearsal struct {
	RemoteProgress *RemoteProgress        `json:"remoteProgress,omitempty"`
	Source         string                 `json:"source"`
	WorkspaceID    string                 `json:"workspaceId"`
	WorkspaceName  string                 `json:"workspaceName"`
	Root           string                 `json:"root,omitempty"`
	RootState      string                 `json:"rootState"`
	ScanComplete   *bool                  `json:"scanComplete"`
	Tools          map[string]string      `json:"tools"`
	Projects       []RehearsalProject     `json:"projects"`
	Credentials    []CredentialReadiness  `json:"credentials"`
	Import         *WorkspaceBundleReview `json:"import,omitempty"`
}

type RehearsalProject struct {
	ID               string              `json:"repositoryId"`
	Path             string              `json:"path"`
	Action           string              `json:"action"`
	Reason           string              `json:"reason,omitempty"`
	Problem          *domain.Diagnostic  `json:"problem,omitempty"`
	Checkout         string              `json:"checkout,omitempty"`
	Branch           *string             `json:"branch,omitempty"`
	Dirty            *bool               `json:"dirty,omitempty"`
	RequiredRevision string              `json:"requiredRevision,omitempty"`
	Remote           string              `json:"remote,omitempty"`
	RemoteAccess     string              `json:"remoteAccess"`
	Transport        string              `json:"transport"`
	Environment      *ProjectEnvironment `json:"environment,omitempty"`
}

type rehearsalOrigin struct {
	source  domain.RepositorySource
	problem error
}

func (s *Store) Rehearse(ctx context.Context, workspaceID string, bundleData []byte, options RehearsalOptions,
	tools map[string]string, lookup func(string) (string, error), probe ToolVersionProbe) (Rehearsal, error) {
	result := Rehearsal{Source: "workspace", RootState: "unlinked", Tools: tools,
		Projects: []RehearsalProject{}, Credentials: []CredentialReadiness{}}
	if !options.CheckRemotes && (options.AllBatches || options.RemoteCursor != "") {
		return result, domain.Fail("INVALID_ARGUMENT", "Enable remote checks to use remote batches.")
	}
	if len(options.CredentialNames) > 32 || (options.Transport != "" && options.Transport != "https" && options.Transport != "ssh") {
		return result, domain.Fail("INVALID_ARGUMENT", "Choose HTTPS or SSH and at most 32 credential entry names.")
	}
	for _, name := range options.CredentialNames {
		if !vaultEntryNamePattern.MatchString(name) {
			return result, domain.Fail("INVALID_ARGUMENT", "Use the exact credential entry name, never its value.")
		}
	}
	var workspace domain.Workspace
	var bundle WorkspaceBundle
	if bundleData != nil {
		var err error
		bundle, workspace, err = s.decodeWorkspaceBundle(bundleData)
		if err != nil {
			return result, err
		}
		result.Source, workspaceID = "bundle", workspace.ID
	}
	result.WorkspaceID = workspaceID
	mappings, pins := bundleRehearsalSources(bundle)
	var snapshot View
	var local *domain.LocalWorkspace
	var others []string
	var selected []savedRestoreProject
	repos := map[string]domain.Repository{}
	origins := map[string]rehearsalOrigin{}
	if err := s.locked(ctx, false, func(data *os.Root) error {
		var err error
		snapshot, err = s.loadBase(data, false)
		if err != nil {
			return err
		}
		current, attached := snapshot.Snapshot.Find(workspaceID)
		local = attached
		if result.Source == "workspace" {
			if current == nil {
				return domain.Fail("RESOURCE_NOT_FOUND", "Select an existing workspace to rehearse.")
			}
			workspace = *current
		} else {
			_, review, err := s.previewWorkspaceImport(snapshot, workspace, domain.Digest(bundleData))
			if err != nil {
				return err
			}
			result.Import = &WorkspaceBundleReview{WorkspaceImportReview: review, Pins: len(pins), Mappings: len(mappings)}
		}
		result.WorkspaceName = workspace.Name
		for _, other := range snapshot.Snapshot.Local.Workspaces {
			if other.WorkspaceID != workspaceID {
				others = append(others, other.Root)
			}
		}
		paths := domain.WorkspacePaths(workspace)
		for _, repo := range workspace.Repositories {
			repos[repo.ID] = repo
		}
		ids := options.RepositoryIDs
		if len(ids) == 0 {
			for _, repo := range workspace.Repositories {
				ids = append(ids, repo.ID)
			}
		}
		selected, err = selectRestoreProjects(nil, repos, paths, ids)
		if err != nil {
			return err
		}
		for _, item := range selected {
			origin := rehearsalProjectSource(data, repos[item.ID], mappings[item.ID])
			if origin.problem != nil && gitProblem(origin.problem).Code != "PLAN_BLOCKED" {
				return origin.problem
			}
			origins[item.ID] = origin
		}
		return nil
	}); err != nil {
		return result, err
	}

	value := options.Root
	if value == "" && local != nil {
		value = local.Root
	}
	var canonical, evidence string
	if value != "" {
		name, token, err := VerifyRoot(value, s.Directory, others)
		if err != nil && options.Root != "" {
			return result, err
		}
		result.Root, result.RootState = value, "unavailable"
		if err == nil {
			canonical, evidence = name, token
			result.Root, result.RootState = canonical, "available"
		}
	}
	layout := SavedRestoreReview{Projects: []SavedRestoreReviewRow{}, Checkouts: map[string][]SavedRestoreCheckout{}}
	if canonical != "" && len(selected) != 0 {
		target := domain.LocalWorkspace{WorkspaceID: workspaceID, Root: canonical}
		if local != nil && sameRehearsalRoot(local.Root, canonical) {
			target = *local
		}
		var err error
		layout, err = s.inspectRestoreLayout(ctx, layout, &workspace, &target, selected, canonical, evidence, false,
			func(repo domain.Repository) (domain.RepositorySource, error) {
				origin := origins[repo.ID]
				return origin.source, origin.problem
			})
		if err != nil {
			return result, err
		}
	} else {
		for _, item := range selected {
			layout.Projects = append(layout.Projects, SavedRestoreReviewRow{
				RestoreSelectionEntry: RestoreSelectionEntry{ID: item.ID, DesiredPath: item.Path},
				Action:                "attention", Reason: "root-unavailable",
			})
		}
	}
	result.ScanComplete = layout.ScanComplete
	if err := s.describeRehearsal(ctx, canonical, evidence, repos, origins, pins, layout, &result, options.Transport, lookup, probe); err != nil {
		return result, err
	}
	if options.CheckRemotes {
		revision := domain.Hash([]any{snapshot.Digest, domain.Digest(bundleData), evidence, workspaceID, selected, options.Transport})
		progress, err := s.checkRehearsalRemotes(ctx, result.Projects, origins, revision, options)
		if err != nil {
			return result, err
		}
		result.RemoteProgress = progress
	}
	if len(options.CredentialNames) != 0 {
		result.Credentials = s.credentialReadiness(ctx, snapshot.Snapshot.Local.Sync, options.CredentialNames)
	}
	if canonical != "" {
		_, latest, err := VerifyRoot(canonical, s.Directory, others)
		if err != nil || evidence != latest {
			return result, domain.Fail("PLAN_STALE", "The rehearsal root changed. Select the folder again.")
		}
	}
	if ctx.Err() != nil {
		return result, domain.Fail("CANCELLED", "The migration rehearsal was cancelled.")
	}
	err := s.locked(ctx, false, func(data *os.Root) error {
		current, err := s.loadBase(data, false)
		if err != nil {
			return err
		}
		if domain.Hash(snapshot.Digest) != domain.Hash(current.Digest) {
			return domain.Fail("PLAN_STALE", "The workspace changed during rehearsal. Run it again.")
		}
		for id, previous := range origins {
			current := rehearsalProjectSource(data, repos[id], mappings[id])
			if domain.Hash(previous.source) != domain.Hash(current.source) || gitProblemCode(previous.problem) != gitProblemCode(current.problem) {
				return domain.Fail("PLAN_STALE", "A repository mapping changed during rehearsal. Run it again.")
			}
		}
		return nil
	})
	return result, err
}

func sameRehearsalRoot(a, b string) bool {
	left, leftErr := os.Stat(a)
	right, rightErr := os.Stat(b)
	return leftErr == nil && rightErr == nil && os.SameFile(left, right)
}

func bundleRehearsalSources(bundle WorkspaceBundle) (map[string]string, map[string]RestorePin) {
	mappings, pins := map[string]string{}, map[string]RestorePin{}
	if bundle.GitLab != nil {
		for _, row := range bundle.GitLab.Entries {
			mappings[row.RepositoryID] = row.Project
		}
	}
	if bundle.Manifest != nil {
		for _, pin := range bundle.Manifest.Entries {
			id := pin.RepositoryID
			if bundle.Manifest.Version == 2 {
				id = pin.PlacementID
			}
			pins[id] = pin
		}
	}
	return mappings, pins
}

func rehearsalProjectSource(data *os.Root, repo domain.Repository, project string) rehearsalOrigin {
	source, err := repositorySource(data, repo)
	if err == nil && project != "" {
		switch {
		case source.Origin == nil:
			source.Origin = gitremote.Project(nil, project)
		case gitLabProject(source.Origin) != project:
			err = domain.Fail("PLAN_BLOCKED", "The bundle's GitLab project differs from this device's mapping.")
		}
	}
	return rehearsalOrigin{source, err}
}

func gitProblemCode(err error) string {
	if err == nil {
		return ""
	}
	return gitProblem(err).Code
}

func (s *Store) describeRehearsal(ctx context.Context, canonical, evidence string, repos map[string]domain.Repository,
	origins map[string]rehearsalOrigin, pins map[string]RestorePin, layout SavedRestoreReview, result *Rehearsal, transport string,
	lookup func(string) (string, error), probe ToolVersionProbe) error {
	var root *os.Root
	if canonical != "" {
		var err error
		root, err = os.OpenRoot(canonical)
		if err != nil {
			return domain.Fail("PLAN_STALE", "The rehearsal root could not be reopened.")
		}
		defer root.Close()
		id, err := fileops.ID(root, ".")
		if err != nil || domain.Digest([]byte(id)) != evidence {
			return domain.Fail("PLAN_STALE", "The rehearsal root changed. Select the folder again.")
		}
	}

	check := projectToolCheck{lookup: lookup, found: map[string]string{}, probe: probe, versions: map[string]ToolVersionReadiness{}}
	for _, row := range layout.Projects {
		if ctx.Err() != nil {
			return domain.Fail("CANCELLED", "The migration rehearsal was cancelled.")
		}
		origin, pin := origins[row.ID], pins[row.ID]
		item := RehearsalProject{ID: row.ID, Path: row.DesiredPath, Action: "review", Reason: row.Reason, Problem: row.Problem,
			RequiredRevision: pin.Revision, Remote: gitremote.ProjectKey(origin.source.Origin), RemoteAccess: "not-checked", Transport: transport}
		if item.Transport == "" {
			item.Transport = pin.Transport
			if item.Transport == "" {
				item.Transport = "https"
			}
		}
		if origin.problem != nil {
			item.Problem = gitProblem(origin.problem)
			item.RemoteAccess = "unknown"
		} else if item.Remote == "" {
			item.RemoteAccess = "no-remote"
		}
		var observed SavedRestoreCheckout
		target := GitTarget{Repository: repos[row.ID], GitLab: gitLabProject(origin.source.Origin)}
		switch row.Action {
		case "clone":
			item.Action = "clone"
		case "existing":
			observed = layout.Checkouts[row.CheckoutGroup][0]
			item.Action = "link"
		case "connected":
			observed = s.inspectRestoreCheckout(ctx, root, *row.boundCandidate, target)
			item.Action = "reuse"
			if observed.head == "" {
				item.Action, item.Reason = "review", "status-unavailable"
			}
		}
		if observed.Path != "" {
			if !verifiedRestoreDirectory(ctx, root, observed.Path, observed.DirectoryIdentity) {
				item.Action, item.Reason = "review", "checkout-changed"
			} else {
				item.Checkout, item.Branch, item.Dirty = observed.Path, observed.Branch, observed.Dirty
				if lookup != nil {
					item.Environment = check.inspect(ctx, root, &domain.Binding{EntityID: item.ID, Kind: "repository",
						ActualPath: observed.Path, DirectoryIdentity: &observed.DirectoryIdentity})
				}
				if pin.Revision != "" && observed.head != pin.Revision {
					item.Action, item.Reason = "review", "pinned-revision"
				}
			}
		}
		result.Projects = append(result.Projects, item)
	}
	return nil
}

type RemoteProgress struct {
	Total       int    `json:"total"`
	Checked     int    `json:"checked"`
	Failed      int    `json:"failed"`
	NextCursor  string `json:"nextCursor,omitempty"`
	RetryCursor string `json:"retryCursor,omitempty"`
}

type rehearsalRoute struct{ Remote, Transport string }

// Cursors select routes only. Access results always come from fresh Git probes.
func (s *Store) checkRehearsalRemotes(ctx context.Context, projects []RehearsalProject, origins map[string]rehearsalOrigin, revision string, options RehearsalOptions) (*RemoteProgress, error) {
	groups := map[rehearsalRoute][]int{}
	var ordered []rehearsalRoute
	for i, item := range projects {
		if item.RemoteAccess != "not-checked" {
			continue
		}
		key := rehearsalRoute{item.Remote, item.Transport}
		if _, exists := groups[key]; !exists {
			ordered = append(ordered, key)
		}
		groups[key] = append(groups[key], i)
	}
	prefix := domain.Hash([]any{revision, ordered, groupsByRoute(ordered, groups)}) + "."
	flags := strings.Repeat("p", len(ordered))
	if options.RemoteCursor != "" {
		var ok bool
		flags, ok = strings.CutPrefix(options.RemoteCursor, prefix)
		if !ok || len(flags) != len(ordered) {
			return nil, domain.Fail("PLAN_STALE", "The rehearsal routes changed. Start a fresh check.")
		}
		if strings.Trim(flags, "pf-") != "" || !strings.Contains(flags, "p") {
			return nil, domain.Fail("INVALID_ARGUMENT", "Invalid remote batch cursor.")
		}
	}
	var pending []rehearsalRoute
	for i, flag := range flags {
		if flag == 'p' {
			pending = append(pending, ordered[i])
		}
	}
	for len(pending) > 0 {
		count := min(remoteAccessLimit, len(pending))
		s.probeRehearsalBatch(ctx, projects, origins, groups, pending[:count])
		if ctx.Err() != nil {
			return nil, domain.Fail("CANCELLED", "Remote checks cancelled. Resume from the last completed batch.")
		}
		if !options.AllBatches {
			break
		}
		pending = pending[count:]
	}
	progress := &RemoteProgress{Total: len(ordered)}
	remaining := []byte(flags)
	for i, key := range ordered {
		switch projects[groups[key][0]].RemoteAccess {
		case "readable":
			remaining[i] = '-'
		case "not-checked":
		default:
			remaining[i] = 'f'
		}
		if remaining[i] != 'p' {
			progress.Checked++
		}
		if remaining[i] == 'f' {
			progress.Failed++
		}
	}
	if progress.Checked < progress.Total {
		progress.NextCursor = prefix + string(remaining)
	} else if progress.Failed > 0 {
		progress.RetryCursor = prefix + strings.ReplaceAll(string(remaining), "f", "p")
	}
	return progress, nil
}

func groupsByRoute(ordered []rehearsalRoute, groups map[rehearsalRoute][]int) [][]int {
	result := make([][]int, len(ordered))
	for i, key := range ordered {
		result[i] = groups[key]
	}
	return result
}

func (s *Store) probeRehearsalBatch(ctx context.Context, projects []RehearsalProject, origins map[string]rehearsalOrigin, groups map[rehearsalRoute][]int, ordered []rehearsalRoute) {
	jobs := make(chan rehearsalRoute, len(ordered))
	for _, key := range ordered {
		jobs <- key
	}
	close(jobs)
	var workers sync.WaitGroup
	for range min(4, len(ordered)) {
		workers.Go(func() {
			for key := range jobs {
				if ctx.Err() != nil {
					return
				}
				group := groups[key]
				origin := origins[projects[group[0]].ID].source.Origin
				state := s.probeRemote(ctx, origin, key.Transport)
				for _, i := range group {
					projects[i].RemoteAccess = state
				}
			}
		})
	}
	workers.Wait()
}
