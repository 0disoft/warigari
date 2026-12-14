package storage

import (
	"context"
	"encoding/json"
	"os"
	"path"
	"regexp"
	"sort"
	"strings"
	"time"
	"warigari/internal/adapters/discovery"
	"warigari/internal/adapters/fileops"
	"warigari/internal/domain"
)

func (s *Store) Scan(ctx context.Context, workspaceID string, options discovery.Options) (discovery.Report, error) {
	view, err := s.Load(ctx)
	if err != nil {
		return discovery.Report{}, err
	}
	workspace, local := view.Snapshot.Find(workspaceID)
	if workspace == nil || local == nil {
		return discovery.Report{}, domain.Fail("RESOURCE_NOT_FOUND", "The explicit workspace is not configured on this device.")
	}
	canonical, evidence, err := VerifyRoot(local.Root, s.Directory, nil)
	if err != nil {
		return discovery.Report{}, err
	}
	data, err := os.OpenRoot(s.Directory)
	if err != nil {
		return discovery.Report{}, err
	}
	defer data.Close()
	options.ResolveGitLab = func(repo domain.Repository) (string, error) { return gitLabForRepository(data, repo) }
	report, err := discovery.Scan(ctx, canonical, *workspace, *local, options, discovery.DefaultLimits)
	if err != nil {
		return report, err
	}
	if options.RepositoryID != "" {
		repository := editRepo(workspace, options.RepositoryID)
		if repository == nil {
			return report, domain.Fail("RESOURCE_NOT_FOUND", "Select a catalog repository with a configured remote.")
		}
		gitlab, err := gitLabForRepository(data, *repository)
		if err != nil {
			return report, err
		}
		if gitlab == "" && repository.GitHub == nil {
			return report, domain.Fail("RESOURCE_NOT_FOUND", "Select a catalog repository with a configured remote.")
		}
		root, err := os.OpenRoot(canonical)
		if err != nil {
			return report, err
		}
		defer root.Close()
		statusCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		for i := range report.Candidates {
			c := &report.Candidates[i]
			if c.ExistingID != nil || !observedRemoteMatches(*c, *repository, gitlab) {
				continue
			}
			c.Checkout = &discovery.Checkout{}
			identity, err := fileops.ID(root, c.Path)
			if err != nil || domain.Digest([]byte(identity)) != c.DirectoryIdentity || statusCtx.Err() != nil {
				continue
			}
			status, _ := s.gitSafe(statusCtx, root, GitTarget{Repository: *repository, GitLab: gitlab, Path: c.Path, Identity: identity, Evidence: c.Evidence})
			if status.Head != "" {
				c.Checkout.Branch = status.Branch
				c.Checkout.Dirty = &status.Dirty
			}
		}
	}
	report.DeviceID = view.Snapshot.Local.DeviceID
	report.CatalogRevision = view.Snapshot.CatalogRevision()
	report.LocalRevision = view.Snapshot.Local.Revision
	report.RootEvidence = evidence
	err = s.locked(ctx, true, func(root *os.Root) error {
		current, err := s.load(root, true)
		if err != nil {
			return err
		}
		if current.Snapshot.CatalogRevision() != report.CatalogRevision || current.Snapshot.Local.Revision != report.LocalRevision {
			return domain.Fail("PLAN_STALE", "Workspace settings changed during discovery. Scan again.")
		}
		_, now, err := VerifyRoot(canonical, s.Directory, nil)
		if err != nil {
			return err
		}
		if now != evidence {
			return domain.Fail("PLAN_STALE", "The root directory changed during discovery.")
		}
		raw, _ := domain.Encode(report)
		if err = s.checkDocument("scan", raw); err != nil {
			return err
		}
		if err = directory(root, "scans"); err != nil {
			return err
		}
		return atomic(root, "scans/"+report.ID+".json", raw)
	})
	return report, err
}

var scanIDPattern = regexp.MustCompile(`^scan_[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func (s *Store) scanReport(root *os.Root, id string) (discovery.Report, error) {
	if !scanIDPattern.MatchString(id) {
		return discovery.Report{}, domain.Fail("INVALID_ARGUMENT", "A valid scan ID is required.")
	}
	data, err := read(root, "scans/"+id+".json")
	if err != nil {
		return discovery.Report{}, domain.Fail("RESOURCE_NOT_FOUND", "The saved scan was not found or is unreadable.")
	}
	if err = s.checkDocument("scan", data); err != nil {
		return discovery.Report{}, err
	}
	var report discovery.Report
	_ = json.Unmarshal(data, &report)
	if report.ID != id {
		return report, domain.Fail("SCHEMA_INVALID", "The scan ID does not match its file.")
	}
	return report, nil
}
func (s *Store) deriveRegistration(ctx context.Context, root *os.Root, base domain.Snapshot, change Change, mappings *[]GitLabMapping) (domain.Snapshot, string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	target := domain.Clone(base)
	w, local := target.Find(change.WorkspaceID)
	if w == nil || local == nil {
		return target, "", domain.Fail("RESOURCE_NOT_FOUND", "The workspace is not configured on this device.")
	}
	scanID, _ := change.Arguments["scanId"].(string)
	report, err := s.scanReport(root, scanID)
	if err != nil {
		return target, "", err
	}
	if report.WorkspaceID != w.ID || report.DeviceID != base.Local.DeviceID {
		return target, "", domain.Fail("PLAN_DEVICE_MISMATCH", "The scan belongs to another workspace or device.")
	}
	if report.CatalogRevision != base.CatalogRevision() || report.LocalRevision != base.Local.Revision {
		return target, "", domain.Fail("PLAN_STALE", "Settings changed after discovery. Scan again before registering.")
	}
	canonical, rootEvidence, err := VerifyRoot(local.Root, s.Directory, nil)
	if err != nil {
		return target, "", err
	}
	if rootEvidence != report.RootEvidence {
		return target, "", domain.Fail("PLAN_STALE", "The scanned root was replaced.")
	}
	fsRoot, err := os.OpenRoot(canonical)
	if err != nil {
		return target, "", err
	}
	defer fsRoot.Close()
	currentPolicy, err := discovery.PolicyFor(fsRoot, w.Scan, discovery.Options{Exclude: report.Policy.Exclude})
	if err != nil {
		return target, "", err
	}
	if currentPolicy.IgnoreDigest != report.Policy.IgnoreDigest {
		return target, "", domain.Fail("PLAN_STALE", "The root ignore file changed after discovery.")
	}
	byID := map[string]discovery.Candidate{}
	byPath := map[string]discovery.Candidate{}
	for _, c := range report.Candidates {
		if _, exists := byID[c.ID]; exists {
			return target, "", domain.Fail("SCHEMA_INVALID", "Duplicate scan candidate IDs.")
		}
		if _, exists := byPath[c.Path]; exists {
			return target, "", domain.Fail("SCHEMA_INVALID", "Duplicate scan candidate paths.")
		}
		byID[c.ID] = c
		byPath[c.Path] = c
	}
	raw, _ := json.Marshal(change.Arguments["candidateIds"])
	var ids []string
	_ = json.Unmarshal(raw, &ids)
	if len(ids) == 0 || len(ids) > 128 {
		return target, "", domain.Fail("INVALID_ARGUMENT", "Select between 1 and 128 candidate IDs.")
	}
	raw, _ = json.Marshal(change.Arguments["remoteChoices"])
	var choices map[string]string
	if err := json.Unmarshal(raw, &choices); err != nil {
		return target, "", domain.Fail("INVALID_ARGUMENT", "Use candidate IDs and named remotes.")
	}
	if len(choices) > len(ids) {
		return target, "", domain.Fail("INVALID_ARGUMENT", "Choose remotes only for selected candidates.")
	}
	usedChoices := 0
	chosen := map[string]discovery.Candidate{}
	for _, id := range ids {
		c, exists := byID[id]
		if !exists {
			return target, "", domain.Fail("RESOURCE_NOT_FOUND", "A selected candidate is absent from this scan.")
		}
		if name, selected := choices[id]; selected {
			github, gitlab := c.SelectGitHubRemote(name), c.SelectGitLabRemote(name)
			if c.ExistingID != nil || (github == nil) == (gitlab == "") {
				return target, "", domain.Fail("INVALID_ARGUMENT", "Choose one named remote from the unregistered checkout's scan results.")
			}
			c.GitHub, c.GitLab = github, gitlab
			usedChoices++
		}
		for {
			if c.Path == "." || path.Clean(c.Path) != c.Path || c.Parent != path.Dir(c.Path) || strings.HasPrefix(c.Path, "/") || strings.HasPrefix(c.Path, "../") {
				return target, "", domain.Fail("SCHEMA_INVALID", "A scan candidate has invalid ancestry.")
			}
			if !c.Registerable && choices[c.ID] == "" {
				return target, "", domain.Fail("USER_SELECTION_REQUIRED", "A selected item or required parent has diagnostics that block registration.")
			}
			chosen[c.Path] = c
			if c.Parent == "." {
				break
			}
			parent, exists := byPath[c.Parent]
			if !exists || parent.Kind != "category" {
				return target, "", domain.Fail("SCHEMA_INVALID", "A required category ancestor is absent from the scan.")
			}
			c = parent
		}
	}
	if usedChoices != len(choices) {
		return target, "", domain.Fail("INVALID_ARGUMENT", "Choose remotes only for selected candidates.")
	}
	paths := []string{}
	for p := range chosen {
		paths = append(paths, p)
	}
	sort.Slice(paths, func(i, j int) bool {
		a, b := strings.Count(paths[i], "/"), strings.Count(paths[j], "/")
		if a != b {
			return a < b
		}
		return paths[i] < paths[j]
	})
	entityIDs := map[string]bool{}
	for _, workspace := range target.Catalog.Workspaces {
		for _, c := range workspace.Categories {
			entityIDs[c.ID] = true
		}
		for _, r := range workspace.Repositories {
			entityIDs[r.ID] = true
		}
	}
	evidence := []string{rootEvidence, domain.Hash(report.Policy)}
	oldTarget := local.TargetRevision
	compatibility := discovery.NewBindingCompatibility(*w, oldTarget, func(repo domain.Repository) (string, error) { return gitLabForRepository(root, repo) })
	added := map[string]bool{}
	for _, p := range paths {
		if ctx.Err() != nil {
			return target, "", domain.Fail("CANCELLED", "Registration inspection was cancelled or reached its time limit.")
		}
		c := chosen[p]
		if c.Path == "." || c.Parent != path.Dir(c.Path) {
			return target, "", domain.Fail("PATH_INVALID", "Invalid scan placement.")
		}
		if err := domain.PortableName(path.Base(p)); err != nil {
			return target, "", err
		}
		observed, err := discovery.Observe(ctx, fsRoot, p)
		if err != nil {
			return target, "", domain.Fail("PLAN_STALE", "A selected path is unavailable, changed, or linked.")
		}
		remoteMatches := observed.Registerable && domain.SameGitHub(observed.GitHub, c.GitHub) && observed.GitLab == c.GitLab
		sameStructure := observed.Structure == c.Structure
		if name, selected := choices[c.ID]; selected {
			if c.GitLab != "" {
				remoteMatches = observed.SelectGitLabRemote(name) == c.GitLab
			} else {
				remoteMatches = c.GitHub != nil && domain.SameGitHub(observed.SelectGitHubRemote(name), c.GitHub)
			}
		}
		// Older saved scans did not carry a GitLab identity. Keep their
		// reviewed local-only behavior for unchanged configurations.
		if c.Structure == "unsupported-remote" && c.GitLab == "" &&
			(observed.Structure == "gitlab" || (len(observed.GitLabChoices()) > 0 && observed.MatchesGitHub(nil))) {
			remoteMatches, sameStructure = true, true
		}
		if !remoteMatches || observed.Evidence != c.Evidence || observed.Kind != c.Kind || !sameStructure {
			return target, "", domain.Fail("PLAN_STALE", "A selected folder or repository identity changed after discovery.")
		}
		evidence = append(evidence, p, c.Evidence, c.EntityID)
		var bound *domain.Binding
		for i := range local.Bindings {
			b := &local.Bindings[i]
			if b.ActualPath == p {
				if bound != nil {
					return target, "", domain.Fail("BINDING_AMBIGUOUS", "More than one binding uses this path.")
				}
				bound = b
			}
		}
		if bound != nil {
			if c.ExistingID == nil || bound.EntityID != c.EntityID || bound.Orphaned || bound.Kind != c.Kind {
				return target, "", domain.Fail("BINDING_AMBIGUOUS", "The selected existing binding changed.")
			}
			if err := compatibility.Check(observed, *bound); err != nil {
				return target, "", err
			}
			identity := observed.DirectoryIdentity
			bound.DirectoryIdentity = &identity
			continue
		}
		if c.ExistingID != nil || entityIDs[c.EntityID] {
			return target, "", domain.Fail("BINDING_AMBIGUOUS", "The proposed identity is already assigned; explicit reconciliation is required.")
		}
		var parentID *string
		if c.Parent != "." {
			id := chosen[c.Parent].EntityID
			parentID = &id
		}
		if c.Kind == "category" {
			w.Categories = append(w.Categories, domain.Category{ID: c.EntityID, ParentID: parentID, Name: path.Base(p)})
		} else {
			w.Repositories = append(w.Repositories, domain.Repository{ID: c.EntityID, CategoryID: parentID, DirectoryName: path.Base(p), GitHub: c.GitHub})
			if c.GitLab != "" {
				evidence = append(evidence, c.GitLab)
				if mappings != nil {
					*mappings = append(*mappings, GitLabMapping{Version: 1, RepositoryID: c.EntityID, Project: c.GitLab})
				}
			}
		}
		local.Bindings = append(local.Bindings, domain.Binding{EntityID: c.EntityID, Kind: c.Kind, ActualPath: p, DirectoryIdentity: &observed.DirectoryIdentity})
		entityIDs[c.EntityID] = true
		added[c.EntityID] = true
	}
	w.Scan = domain.Scan{Disabled: report.Policy.Disabled, Patterns: report.Policy.Patterns}
	target.Refresh()
	revision := target.CatalogRevision()
	w, local = target.Find(change.WorkspaceID)
	_ = w
	for i := range local.Bindings {
		b := &local.Bindings[i]
		if added[b.EntityID] || (!b.Orphaned && oldTarget != nil && b.AppliedRevision != nil && *b.AppliedRevision == *oldTarget) {
			b.AppliedRevision = &revision
		}
	}
	local.TargetRevision = &revision
	target.Refresh()
	return target, domain.Hash(evidence), nil
}

// RegistrationPaths includes the automatically selected ancestors for review.
func RegistrationPaths(plan WorkspacePlan) []string {
	result := []string{}
	if plan.Command != "scan.register" {
		return result
	}
	_, local := plan.Draft.Find(plan.Plan.WorkspaceID)
	if local != nil {
		for _, b := range local.Bindings {
			result = append(result, b.ActualPath)
		}
	}
	sort.Strings(result)
	return result
}
