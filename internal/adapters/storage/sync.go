package storage

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/gofrs/flock"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"warigari/internal/domain"
)

type SyncPlan struct {
	Format         string                 `json:"format"`
	Version        int                    `json:"schemaVersion"`
	ID             string                 `json:"id"`
	DeviceID       string                 `json:"deviceId"`
	Command        string                 `json:"command"`
	State          string                 `json:"state"`
	Created        string                 `json:"createdAt"`
	RequestID      string                 `json:"requestId"`
	Digest         string                 `json:"requestDigest"`
	Arguments      map[string]any         `json:"arguments"`
	Initialized    bool                   `json:"baseInitialized"`
	Before         domain.Snapshot        `json:"before"`
	Configuration  domain.Sync            `json:"configuration"`
	RemoteHead     string                 `json:"remoteHead"`
	RemotePresent  bool                   `json:"remoteCatalogPresent"`
	Remote         domain.Catalog         `json:"remote"`
	Target         domain.Catalog         `json:"target"`
	Decisions      map[string]string      `json:"decisions"`
	Conflicts      []domain.MergeConflict `json:"conflicts"`
	GitLabMappings []CatalogGitLabEntry   `json:"gitLabMappings,omitempty"`
	LegacyGitLab   []CatalogGitLabEntry   `json:"legacyGitLab,omitempty"`
}
type SyncOperation struct {
	Format    string             `json:"format"`
	Version   int                `json:"schemaVersion"`
	ID        string             `json:"id"`
	Plan      SyncPlan           `json:"plan"`
	RequestID string             `json:"requestId"`
	Digest    string             `json:"requestDigest"`
	State     string             `json:"state"`
	Commit    string             `json:"commit"`
	Started   string             `json:"startedAt"`
	Finished  *string            `json:"finishedAt"`
	Cancel    bool               `json:"cancelRequested"`
	Accepted  bool               `json:"metadataAccepted"`
	Error     *domain.Diagnostic `json:"error"`
}

var automaticCatalogDownloadDigest = domain.Hash("automatic catalog download")

func (operation SyncOperation) Trigger() string {
	if (operation.Plan.Command == "sync.download" && operation.Digest == automaticCatalogDownloadDigest) ||
		(operation.Plan.Command == "sync.upload" && operation.Digest == automaticCatalogUploadDigest) {
		return "automatic"
	}
	return "manual"
}

func (s *Store) syncCache(ctx context.Context) (*flock.Flock, string, error) {
	var lease *flock.Flock
	var cache string
	err := s.locked(ctx, true, func(root *os.Root) error {
		var err error
		lease, cache, err = s.syncCacheLocked(root)
		return err
	})
	return lease, cache, err
}

// TryLock is nonblocking, so a lease owner waiting for the store lock cannot deadlock admission.
func (s *Store) syncCacheLocked(root *os.Root) (*flock.Flock, string, error) {
	if err := directory(root, "sync-cache"); err != nil {
		return nil, "", err
	}
	path := filepath.Join(s.Directory, "sync-cache")
	lock := flock.New(filepath.Join(path, ".lock"), flock.SetPermissions(0600))
	ok, e := lock.TryLock()
	if e != nil || !ok {
		_ = lock.Close()
		return nil, "", domain.Fail("STATE_LOCKED", "Another catalog transport operation owns the private object cache.")
	}
	return lock, filepath.Join(path, "objects.git"), nil
}
func syncURL(c domain.Sync) string {
	if c.Transport == "ssh" {
		return "git@github.com:" + c.Repository.Owner + "/" + c.Repository.Name + ".git"
	}
	return "https://github.com/" + c.Repository.Owner + "/" + c.Repository.Name + ".git"
}

var objectID = regexp.MustCompile(`^(?:[0-9a-f]{40}|[0-9a-f]{64})$`)

func (s *Store) syncAccess(ctx context.Context, c domain.Sync, write bool) error {
	selected, e := s.selectedGitHub(ctx)
	if e != nil {
		return e
	}
	if selected == "" || selected != c.Account {
		return domain.Fail("ACCOUNT_CHANGED", "Select the catalog connection's GitHub account explicitly before transport.")
	}
	if _, e = s.gitClient().Active(ctx, c.Account); e != nil {
		return e
	}
	repository, e := s.gitClient().PrivateRepository(ctx, c.Repository)
	if e != nil {
		return e
	}
	if write && repository.Permission != "ADMIN" && repository.Permission != "MAINTAIN" && repository.Permission != "WRITE" {
		return domain.Fail("ACCESS_DENIED", "The selected account does not have confirmed write permission for this private repository.")
	}
	return nil
}
func (s *Store) observeCatalog(ctx context.Context, cache string, c domain.Sync, acceptedHead string) (string, domain.Catalog, bool, error) {
	empty := domain.EmptyCatalog()
	client := s.gitClient()
	if _, e := client.CatalogGit(ctx, "", "check-ref-format", "refs/heads/"+c.Branch); e != nil {
		return "", empty, false, domain.Fail("INVALID_ARGUMENT", "Select an ordinary Git branch name.")
	}
	if _, e := os.Lstat(cache); errors.Is(e, os.ErrNotExist) {
		if _, e = client.CatalogGit(ctx, "", "init", "--bare", "--template=", cache); e != nil {
			return "", empty, false, e
		}
	} else if e != nil {
		return "", empty, false, e
	} else {
		info, e := os.Lstat(cache)
		if e != nil || info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
			return "", empty, false, domain.Fail("IO_FAILED", "The private Git object cache must be an ordinary owned directory.")
		}
	}
	root, e := os.OpenRoot(cache)
	if e != nil {
		return "", empty, false, e
	}
	_ = root.Close()
	refs, e := client.CatalogGit(ctx, cache, "ls-remote", "--heads", "--", syncURL(c))
	if e != nil {
		return "", empty, false, e
	}
	head := ""
	for _, line := range strings.Split(string(refs), "\n") {
		fields := strings.Fields(line)
		if len(fields) == 2 && fields[1] == "refs/heads/"+c.Branch {
			head = fields[0]
		}
	}
	if head == "" {
		if len(refs) > 0 {
			return "", empty, false, domain.Fail("RESOURCE_NOT_FOUND", "The selected branch is missing from this nonempty repository. Choose its actual branch explicitly.")
		}
		return "", empty, false, nil
	}
	if !objectID.MatchString(head) {
		return "", empty, false, domain.Fail("GIT_FAILED", "The remote branch observation is malformed.")
	}
	if head == acceptedHead {
		return head, empty, false, nil
	}
	if _, e = client.CatalogGit(ctx, cache, "fetch", "--no-tags", "--no-recurse-submodules", "--", syncURL(c), "refs/heads/"+c.Branch); e != nil {
		return "", empty, false, e
	}
	resolved, e := client.CatalogGit(ctx, cache, "rev-parse", "--verify", "FETCH_HEAD^{commit}")
	if e != nil {
		return "", empty, false, e
	}
	head = string(resolved)
	if !objectID.MatchString(head) {
		return "", empty, false, domain.Fail("GIT_FAILED", "The fetched commit observation is malformed.")
	}
	entry, e := client.CatalogGit(ctx, cache, "ls-tree", head, "--", "catalog.json")
	if e != nil {
		return "", empty, false, e
	}
	if len(entry) == 0 {
		return head, empty, false, nil
	}
	fields := strings.Fields(string(entry))
	if len(fields) != 4 || fields[0] != "100644" || fields[1] != "blob" || fields[3] != "catalog.json" || !objectID.MatchString(fields[2]) {
		return "", empty, false, domain.Fail("SCHEMA_INVALID", "catalog.json must be one ordinary non-executable blob; existing remote content was preserved.")
	}
	raw, e := client.CatalogGit(ctx, cache, "cat-file", "blob", fields[2])
	if e != nil {
		return "", empty, false, e
	}
	if e = s.checkDocument("catalog", raw); e != nil {
		return "", empty, false, e
	}
	var catalog domain.Catalog
	if json.Unmarshal(raw, &catalog) != nil {
		return "", empty, false, domain.Fail("SCHEMA_INVALID", "The shared catalog cannot be decoded.")
	}
	if catalog.Version == 2 {
		profiles, err := s.readCatalogProfiles(ctx, cache, head)
		if err != nil {
			return "", empty, false, err
		}
		if profiles != nil {
			if len(catalog.Profiles) != 0 {
				return "", empty, false, domain.Fail("SCHEMA_INVALID", "The remote contains both inline and separate restore profiles.")
			}
			catalog.Profiles = profiles
			if err := s.Validator.CheckTyped("catalog", catalog, nil); err != nil {
				return "", empty, false, err
			}
		}
	}
	return head, catalog.Canonical(), true, nil
}
func (s *Store) syncView(root *os.Root, persist bool) (View, error) {
	view, e := s.load(root, true)
	if e != nil {
		return view, e
	}
	if !view.Initialized {
		id, e := s.Seed(root, persist)
		if e != nil {
			return view, e
		}
		view.Snapshot = domain.Empty(id)
	}
	return view, nil
}
func syncConnection(arguments map[string]any, previous *domain.Sync, account string) domain.Sync {
	configuration := domain.Sync{Account: account, Branch: argString(arguments, "branch"), Transport: argString(arguments, "transport")}
	raw, _ := json.Marshal(arguments["repository"])
	_ = json.Unmarshal(raw, &configuration.Repository)
	if configuration.Branch == "" {
		configuration.Branch = "main"
	}
	if configuration.Transport == "" {
		configuration.Transport = "https"
	}
	if previous != nil && previous.Repository == configuration.Repository && previous.Branch == configuration.Branch {
		configuration.AcceptedRevision = previous.AcceptedRevision
		configuration.RemoteRevision = previous.RemoteRevision
	}
	return configuration
}

func (p SyncPlan) compareCatalog(v *domain.Validator) (domain.Catalog, []domain.MergeConflict, error) {
	if migrating, _ := p.Arguments["migrateCatalog"].(bool); migrating {
		target, err := p.migrationTarget(v)
		return target, []domain.MergeConflict{}, err
	}
	base := domain.EmptyCatalog()
	if p.Before.SyncBase != nil {
		base = *p.Before.SyncBase
	} else {
		base.Version = p.Before.Catalog.Version
	}
	if !p.RemotePresent {
		p.Remote.Version = p.Before.Catalog.Version
	}
	return domain.MergeCatalog(base, p.Before.Catalog, p.Remote, p.Decisions, v)
}

func (p SyncPlan) migrationTarget(v *domain.Validator) (domain.Catalog, error) {
	if len(p.Decisions) != 0 {
		return domain.Catalog{}, domain.Fail("INVALID_ARGUMENT", "A catalog migration does not accept merge decisions.")
	}
	before := p.Before.Catalog
	base := p.Before.SyncBase
	if before.Version != 1 || !p.RemotePresent || (base != nil && domain.Hash(base.Canonical()) != p.Before.CatalogRevision()) {
		return domain.Catalog{}, domain.Fail("PLAN_BLOCKED", "Finish ordinary catalog synchronization before reviewing a migration.")
	}
	if p.Command == "sync.download" && p.Remote.Version == 2 && (base != nil || len(before.Workspaces) == 0) {
		return p.Remote.Canonical(), nil
	}
	if p.Command != "sync.upload" || base == nil || p.Remote.Version != 1 || p.Configuration.RemoteRevision == nil ||
		*p.Configuration.RemoteRevision != "git:"+p.RemoteHead || domain.Hash(p.Remote.Canonical()) != p.Before.CatalogRevision() {
		return domain.Catalog{}, domain.Fail("PLAN_BLOCKED", "Upload migration requires the exact accepted version 1 catalog commit.")
	}
	workspaces := catalogGitLabWorkspaces(before)
	shared := map[string]string{}
	for _, entry := range p.LegacyGitLab {
		if workspaces[entry.RepositoryID] == entry.WorkspaceID {
			shared[entry.RepositoryID] = entry.Project
		}
	}
	target := domain.UpgradeCatalog(before, shared)
	return target, v.CheckTyped("catalog", target, nil)
}

func (s *Store) validateSyncPlan(p SyncPlan) error {
	if p.DeviceID != p.Before.Local.DeviceID || p.ID == "" {
		return domain.Fail("SCHEMA_INVALID", "Sync plan device associations do not match.")
	}
	if _, e := s.snapshotBytes(p.Before); e != nil {
		return e
	}
	if e := s.Validator.CheckTyped("request", map[string]any{"apiVersion": 1, "requestId": p.RequestID, "command": p.Command, "mode": "plan", "arguments": p.Arguments}, nil); e != nil {
		return e
	}
	if e := validateCatalogGitLabPlan(p); e != nil {
		return e
	}
	if len(p.LegacyGitLab) > 0 && (p.Command != "sync.upload" || p.Arguments["migrateCatalog"] != true || !validCatalogGitLabEntries(p.LegacyGitLab)) {
		return domain.Fail("SCHEMA_INVALID", "Legacy shared mappings are only valid on a catalog migration upload.")
	}
	if p.Command == "sync.connect" {
		expected := syncConnection(p.Arguments, p.Before.Local.Sync, p.Configuration.Account)
		if domain.Hash(expected) != domain.Hash(p.Configuration) || p.Configuration.Repository != expected.Repository || p.Configuration.Branch != expected.Branch || p.Configuration.Transport != expected.Transport || p.Configuration.Account == "" || domain.Hash(p.Target) != domain.Hash(p.Before.Catalog.Canonical()) || len(p.Conflicts) != 0 {
			return domain.Fail("SCHEMA_INVALID", "The connection plan does not match its typed intent.")
		}
		return nil
	}
	if p.Command != "sync.upload" && p.Command != "sync.download" {
		return domain.Fail("SCHEMA_INVALID", "Unsupported catalog transfer command.")
	}
	if p.Before.Local.Sync == nil || domain.Hash(*p.Before.Local.Sync) != domain.Hash(p.Configuration) {
		return domain.Fail("SCHEMA_INVALID", "The transfer configuration differs from its captured local state.")
	}
	target, conflicts, e := p.compareCatalog(s.Validator)
	if e != nil {
		return e
	}
	if domain.Hash(target) != domain.Hash(p.Target) || domain.Hash(conflicts) != domain.Hash(p.Conflicts) {
		return domain.Fail("SCHEMA_INVALID", "The sync draft or conflict decisions differ from the baseline comparison.")
	}
	if (p.State == "blocked") != (len(p.Conflicts) > 0) && p.State != "cancelled" {
		return domain.Fail("SCHEMA_INVALID", "The conflict state does not match the plan.")
	}
	return nil
}
func (s *Store) syncPlans(root *os.Root) ([]SyncPlan, error) {
	out := []SyncPlan{}
	if root == nil {
		return out, nil
	}
	entries, e := list(root, "sync-plans")
	if errors.Is(e, os.ErrNotExist) {
		return out, nil
	}
	if e != nil {
		return nil, e
	}
	for _, entry := range entries {
		if !planFile.MatchString(entry.Name()) {
			continue
		}
		raw, e := read(root, "sync-plans/"+entry.Name())
		if e != nil {
			return nil, e
		}
		if e = s.checkDocument("sync-plan", raw); e != nil {
			return nil, e
		}
		var p SyncPlan
		_ = json.Unmarshal(raw, &p)
		if p.ID+".json" != entry.Name() {
			return nil, domain.Fail("SCHEMA_INVALID", "A sync plan filename does not match its identity.")
		}
		if e = s.validateSyncPlan(p); e != nil {
			return nil, e
		}
		out = append(out, p)
	}
	return out, nil
}
func (s *Store) saveSyncPlan(root *os.Root, p SyncPlan) error {
	raw, _ := domain.Encode(p)
	if e := s.checkDocument("sync-plan", raw); e != nil {
		return e
	}
	if e := directory(root, "sync-plans"); e != nil {
		return e
	}
	return atomic(root, "sync-plans/"+p.ID+".json", raw)
}
func (s *Store) SyncPrepare(ctx context.Context, c Change, persist bool) (SyncPlan, error) {
	return s.prepareSync(ctx, c, persist, false, "")
}

type AutomaticCatalogCheck struct {
	State       string
	Commit      string
	OperationID string
}

// AutoDownload accepts catalog metadata through the same guarded transfer as a manual download.
func (s *Store) AutoDownload(ctx context.Context) (AutomaticCatalogCheck, error) {
	change := Change{
		Command:       "sync.download",
		RequestID:     domain.ID("req"),
		RequestDigest: automaticCatalogDownloadDigest,
		Arguments:     map[string]any{},
	}
	plan, err := s.prepareSync(ctx, change, false, true, "")
	outcome := AutomaticCatalogCheck{State: "failed", Commit: plan.RemoteHead}
	if err != nil {
		return outcome, err
	}
	if plan.ID == "" {
		switch {
		case plan.Configuration.Branch == "":
			outcome.State = "unconfigured"
		case !plan.RemotePresent:
			outcome.State = "no-catalog"
		default:
			outcome.State = "current"
		}
		return outcome, nil
	}
	if plan.State == "blocked" {
		outcome.State = "conflict"
		return outcome, nil
	}

	op, err := s.SyncApply(ctx, plan, change.RequestID, change.RequestDigest)
	outcome.OperationID = op.ID
	if err != nil {
		return outcome, err
	}
	if op.Error != nil {
		return outcome, domain.Fail(op.Error.Code, op.Error.Message)
	}
	if !op.Accepted || op.State != "succeeded" {
		return outcome, domain.Fail("INTERRUPTED", "The automatic catalog download was not accepted.")
	}
	outcome.State = "applied"
	return outcome, nil
}

func (s *Store) prepareSync(ctx context.Context, c Change, persist, automatic bool, uploadRevision string) (SyncPlan, error) {
	var p SyncPlan
	var view View
	e := s.locked(ctx, persist, func(root *os.Root) error {
		var e error
		view, e = s.syncView(root, persist)
		if e != nil {
			return e
		}
		if automatic && c.Command == "sync.upload" {
			if e = checkAutomaticUpload(root, view.Snapshot, uploadRevision); e != nil {
				return e
			}
		}
		if automatic && view.Snapshot.Local.Sync == nil {
			return nil
		}
		if e = s.guardOperations(root); e != nil {
			return e
		}
		if automatic {
			// The background check uses a fresh request and keeps no preview.
			return nil
		}
		if r, e := s.receiptByRequest(root, view.Snapshot, c.RequestID, c.RequestDigest); e != nil {
			return e
		} else if r != nil {
			return domain.Fail("REQUEST_ID_REUSED", "This request has committed; inspect its original operation or use a fresh planning ID.")
		}
		plans, e := s.syncPlans(root)
		if e != nil {
			return e
		}
		for _, old := range plans {
			if old.RequestID == c.RequestID {
				if old.Digest != c.RequestDigest {
					return domain.Fail("REQUEST_ID_REUSED", "This sync request has another body.")
				}
				p = old
				return nil
			}
		}
		return nil
	})
	if e != nil || p.ID != "" {
		return p, e
	}
	configuration := domain.Sync{}
	if c.Command == "sync.connect" {
		account, e := s.selectedGitHub(ctx)
		if e != nil {
			return p, e
		}
		configuration = syncConnection(c.Arguments, view.Snapshot.Local.Sync, account)
		if configuration.Account == "" {
			return p, domain.Fail("USER_SELECTION_REQUIRED", "Authenticate and explicitly select a GitHub account before connecting.")
		}
	} else {
		if view.Snapshot.Local.Sync == nil {
			if automatic {
				return p, nil
			}
			return p, domain.Fail("USER_SELECTION_REQUIRED", "Connect a private catalog repository first.")
		}
		if view.Snapshot.Local.Sync.AcceptedRevision != nil && view.Snapshot.SyncBase == nil {
			return p, domain.Fail("SCHEMA_INVALID", "The accepted baseline content is missing. Existing state was preserved.")
		}
		configuration = *view.Snapshot.Local.Sync
	}
	if e = s.syncAccess(ctx, configuration, c.Command == "sync.upload"); e != nil {
		return p, e
	}
	lock, cache, e := s.syncCache(ctx)
	if e != nil {
		return p, e
	}
	defer lock.Close()
	acceptedHead := ""
	autoDownload := automatic && c.Command == "sync.download"
	if autoDownload && view.Snapshot.SyncBase != nil && configuration.RemoteRevision != nil {
		acceptedHead = strings.TrimPrefix(*configuration.RemoteRevision, "git:")
	}
	head, remote, present, e := s.observeCatalog(ctx, cache, configuration, acceptedHead)
	if e != nil {
		return p, e
	}
	if autoDownload && ((head != "" && head == acceptedHead) || (!present && view.Snapshot.SyncBase == nil)) {
		p.Configuration, p.RemoteHead, p.RemotePresent = configuration, head, present || head == acceptedHead && head != ""
		return p, nil
	}
	if c.Command != "sync.connect" && view.Snapshot.SyncBase != nil && !present {
		return p, domain.Fail("SCHEMA_INVALID", "The previously accepted catalog file or branch is missing. Existing baselines and remote content were preserved.")
	}
	if c.Command == "sync.download" && !present {
		return p, domain.Fail("RESOURCE_NOT_FOUND", "This branch has no catalog.json. Upload a reviewed initial catalog first.")
	}
	if c.Arguments["gitLabRepositoryIds"] != nil {
		if view.Snapshot.Catalog.Version == 2 || c.Arguments["migrateCatalog"] == true {
			return p, domain.Fail("INVALID_ARGUMENT", "Use a reviewed repository source for a version 2 catalog.")
		}
		if _, e := s.readCatalogGitLab(ctx, cache, head); e != nil {
			return p, e
		}
	}
	p = SyncPlan{Format: "warigari.sync-plan", Version: 1, ID: domain.ID("plan"), DeviceID: view.Snapshot.Local.DeviceID, Command: c.Command, State: "ready", Created: time.Now().UTC().Format(time.RFC3339Nano), RequestID: c.RequestID, Digest: c.RequestDigest, Arguments: c.Arguments, Initialized: view.Initialized, Before: snapshotForPlan(view.Snapshot), Configuration: configuration, RemoteHead: head, RemotePresent: present, Remote: remote, Target: view.Snapshot.Catalog.Canonical(), Decisions: map[string]string{}, Conflicts: []domain.MergeConflict{}}
	if c.Command == "sync.upload" && c.Arguments["migrateCatalog"] == true {
		document, err := s.readCatalogGitLab(ctx, cache, head)
		if err != nil {
			return p, err
		}
		p.LegacyGitLab = document.Entries
	}
	if c.Command != "sync.connect" {
		p.Target, p.Conflicts, e = p.compareCatalog(s.Validator)
		if e != nil {
			return p, e
		}
		if len(p.Conflicts) > 0 {
			p.State = "blocked"
		}
	}
	e = s.locked(ctx, persist, func(root *os.Root) error {
		current, e := s.syncView(root, persist)
		if e != nil {
			return e
		}
		if current.Initialized != view.Initialized || current.Snapshot.CatalogRevision() != view.Snapshot.CatalogRevision() || current.Snapshot.Local.Revision != view.Snapshot.Local.Revision {
			return domain.Fail("PLAN_STALE", "Local state changed during the remote preview.")
		}
		p.GitLabMappings, e = selectedCatalogGitLab(root, p)
		if e != nil {
			return e
		}
		if e = s.validateSyncPlan(p); e != nil {
			return e
		}
		if persist {
			return s.saveSyncPlan(root, p)
		}
		return nil
	})
	return p, e
}
func (s *Store) SyncPlans(ctx context.Context) ([]SyncPlan, error) {
	var out []SyncPlan
	e := s.locked(ctx, false, func(root *os.Root) error { var e error; out, e = s.syncPlans(root); return e })
	return out, e
}
func (s *Store) SyncPlan(ctx context.Context, id string) (*SyncPlan, error) {
	plans, e := s.SyncPlans(ctx)
	if e != nil {
		return nil, e
	}
	for _, p := range plans {
		if p.ID == id {
			return &p, nil
		}
	}
	return nil, nil
}
func (s *Store) SyncResolve(ctx context.Context, id, request, digest string, resolutions []map[string]any, persist bool) (SyncPlan, error) {
	var result SyncPlan
	e := s.locked(ctx, persist, func(root *os.Root) error {
		if e := s.guardOperations(root); e != nil {
			return e
		}
		view, e := s.syncView(root, persist)
		if e != nil {
			return e
		}
		plans, e := s.syncPlans(root)
		if e != nil {
			return e
		}
		for _, p := range plans {
			if p.RequestID == request {
				if p.Digest != digest {
					return domain.Fail("REQUEST_ID_REUSED", "This resolution request has another body.")
				}
				result = p
				return nil
			}
		}
		for _, p := range plans {
			if p.ID != id {
				continue
			}
			if p.State != "blocked" {
				return domain.Fail("PLAN_BLOCKED", "Only a blocked synchronization comparison can be resolved.")
			}
			if p.Before.CatalogRevision() != view.Snapshot.CatalogRevision() || p.Before.Local.Revision != view.Snapshot.Local.Revision {
				return domain.Fail("PLAN_STALE", "Local state changed. Fetch a new comparison.")
			}
			p.ID = domain.ID("plan")
			p.Created = time.Now().UTC().Format(time.RFC3339Nano)
			p.RequestID = request
			p.Digest = digest
			for _, r := range resolutions {
				conflictID := argString(r, "conflictId")
				found := false
				for _, conflict := range p.Conflicts {
					found = found || conflict.ID == conflictID
				}
				if !found {
					return domain.Fail("INVALID_ARGUMENT", "The selected conflict is not in this comparison.")
				}
				p.Decisions[conflictID] = argString(r, "choice")
			}
			p.Target, p.Conflicts, e = p.compareCatalog(s.Validator)
			if e != nil {
				return e
			}
			p.State = "ready"
			if len(p.Conflicts) > 0 {
				p.State = "blocked"
			}
			if e := validateCatalogGitLabPlan(p); e != nil {
				return e
			}
			result = p
			if persist {
				return s.saveSyncPlan(root, p)
			}
			return nil
		}
		return domain.Fail("RESOURCE_NOT_FOUND", "The sync plan was not found.")
	})
	return result, e
}

// createSyncCommit writes the catalog object locally. The caller records its ID before pushing.
func (s *Store) createSyncCommit(ctx context.Context, cache, head string, op SyncOperation) (string, error) {
	catalog := op.Plan.Target.Canonical()
	catalog.Profiles = nil
	raw, err := domain.Encode(catalog)
	if err != nil {
		return "", err
	}
	if err := s.checkDocument("catalog", raw); err != nil {
		return "", err
	}
	if _, e := s.gitClient().CatalogGit(ctx, cache, "read-tree", "--empty"); e != nil {
		return "", e
	}
	if head != "" {
		if _, e := s.gitClient().CatalogGit(ctx, cache, "read-tree", head); e != nil {
			return "", e
		}
	}
	if err := s.indexSyncFile(ctx, cache, op.ID, "catalog.json", raw); err != nil {
		return "", err
	}
	if err := s.indexSessions(ctx, cache, head, op); err != nil {
		return "", err
	}
	if err := s.indexCatalogProfiles(ctx, cache, head, op); err != nil {
		return "", err
	}
	if len(op.Plan.GitLabMappings) > 0 {
		mappings, err := s.mergeCatalogGitLab(ctx, cache, head, op.Plan.GitLabMappings)
		if err != nil {
			return "", err
		}
		if err := s.indexSyncFile(ctx, cache, op.ID, catalogGitLabFile, mappings); err != nil {
			return "", err
		}
	}
	tree, e := s.gitClient().CatalogGit(ctx, cache, "write-tree")
	if e != nil || !objectID.Match(tree) {
		if e == nil {
			e = domain.Fail("GIT_FAILED", "Git returned an invalid tree identity.")
		}
		return "", e
	}
	args := []string{"commit-tree", string(tree), "-m", "Update Warigari catalog"}
	if head != "" {
		args = append(args, "-p", head)
	}
	commit, e := s.gitClient().CatalogGit(ctx, cache, args...)
	if e != nil || !objectID.Match(commit) {
		if e == nil {
			e = domain.Fail("GIT_FAILED", "Git returned an invalid commit identity.")
		}
		return "", e
	}
	return string(commit), nil
}

func (s *Store) indexSyncFile(ctx context.Context, cache, operationID, name string, data []byte) error {
	temporary := "sync-cache/" + operationID + "-" + name
	if err := s.locked(ctx, true, func(root *os.Root) error { return atomic(root, temporary, data) }); err != nil {
		return err
	}
	blob, err := s.gitClient().CatalogGit(ctx, cache, "hash-object", "-w", "--no-filters", "--", filepath.Join(s.Directory, temporary))
	if err != nil {
		return err
	}
	if !objectID.Match(blob) {
		return domain.Fail("GIT_FAILED", "Git returned an invalid catalog object identity.")
	}
	_, err = s.gitClient().CatalogGit(ctx, cache, "update-index", "--add", "--cacheinfo", "100644,"+string(blob)+","+name)
	return err
}

// pushSyncCommit reports whether a failure may have left a remote commit.
func (s *Store) pushSyncCommit(ctx context.Context, cache string, op SyncOperation) (bool, error) {
	if _, e := s.gitClient().CatalogGit(ctx, cache, "push", "--porcelain", "--no-follow-tags", "--recurse-submodules=no", "--", syncURL(op.Plan.Configuration), op.Commit+":refs/heads/"+op.Plan.Configuration.Branch); e != nil {
		problem := gitProblem(e)
		if problem.Code == "GIT_DIVERGED" {
			return false, domain.Fail("PLAN_STALE", "The remote rejected this catalog commit. Fetch and compare again; nothing was forced.")
		}
		return true, e
	}
	if s.Fault != nil {
		if e := s.Fault("after-sync-push"); e != nil {
			return true, e
		}
	}
	latest, _, _, e := s.observeCatalog(ctx, cache, op.Plan.Configuration, "")
	if e != nil {
		return true, e
	}
	if latest == "" {
		return true, domain.Fail("INTERRUPTED", "The pushed commit could not be confirmed.")
	}
	if _, e := s.gitClient().CatalogGit(ctx, cache, "merge-base", "--is-ancestor", op.Commit, latest); e != nil {
		return true, domain.Fail("INTERRUPTED", "Remote acceptance could not be confirmed. Inspect the operation before proceeding.")
	}
	return false, nil
}
