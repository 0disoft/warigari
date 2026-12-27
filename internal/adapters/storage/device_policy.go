package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"regexp"
	"slices"
	"warigari/internal/domain"
)

const policyFile = "placement-policy.json"

type exclusion struct {
	Workspace  string `json:"workspaceId"`
	Repository string `json:"repositoryId"`
}

type placementPolicy struct {
	Version  int         `json:"schemaVersion"`
	Device   string      `json:"deviceId"`
	Revision string      `json:"revision"`
	Excluded []exclusion `json:"excluded"`
}

type excludedProject struct {
	exclusion
	WorkspaceName string `json:"workspaceName"`
	Path          string `json:"path"`
	Reason        string `json:"reason"`
}

type DeviceExclusions struct {
	Revision string            `json:"revision"`
	Projects []excludedProject `json:"projects"`
}

var policyWorkspace = regexp.MustCompile("^ws_[a-f0-9]{8}-[a-f0-9]{4}-4[a-f0-9]{3}-[89ab][a-f0-9]{3}-[a-f0-9]{12}$")
var policyRevision = regexp.MustCompile("^sha256:[a-f0-9]{64}$")

func readPolicy(root *os.Root, device string) (placementPolicy, error) {
	empty := placementPolicy{Version: 1, Device: device, Excluded: []exclusion{}}
	if root == nil {
		return empty, nil
	}
	raw, err := read(root, policyFile)
	if errors.Is(err, os.ErrNotExist) {
		return empty, nil
	}
	if err != nil {
		return empty, err
	}
	var p placementPolicy
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if _, err = domain.Parse(raw); err != nil || dec.Decode(&p) != nil || p.Excluded == nil || !policyRevision.MatchString(p.Revision) {
		return empty, domain.Fail("SCHEMA_INVALID", "Cannot verify the device placement policy.")
	}
	if p.Version != 1 {
		return empty, domain.Fail("SCHEMA_UNSUPPORTED", "This placement policy requires a different application version.")
	}
	if p.Device != device {
		return empty, domain.Fail("PLAN_DEVICE_MISMATCH", "This placement policy belongs to another device.")
	}
	seen := map[exclusion]bool{}
	for _, item := range p.Excluded {
		if !policyWorkspace.MatchString(item.Workspace) || !restoreRepositoryID.MatchString(item.Repository) || seen[item] {
			return empty, domain.Fail("SCHEMA_INVALID", "Invalid placement policy entry.")
		}
		seen[item] = true
	}
	return p, nil
}

func (s *Store) policy(view View) (placementPolicy, error) {
	if !view.Initialized {
		return placementPolicy{}, nil
	}
	root, err := os.OpenRoot(s.Directory)
	if err != nil {
		return placementPolicy{}, err
	}
	defer root.Close()
	return readPolicy(root, view.Snapshot.Local.DeviceID)
}

// Remove only ancestor branches whose last child was excluded. Empty folders
// explicitly present in the catalog and existing bindings remain independent.
func (p placementPolicy) omitted(w *domain.Workspace, local *domain.LocalWorkspace) map[string]string {
	if len(p.Excluded) == 0 {
		return nil
	}
	omitted := map[string]string{}
	bound := bindingsByID(local)
	for _, item := range p.Excluded {
		if item.Workspace == w.ID && bound[item.Repository] == nil {
			omitted[item.Repository] = "device-excluded"
		}
	}
	if len(omitted) == 0 {
		return nil
	}
	children := map[string]int{}
	parents := map[string]*string{}
	var queue []string
	for _, cat := range w.Categories {
		parents[cat.ID] = cat.ParentID
		if cat.ParentID != nil {
			children[*cat.ParentID]++
		}
	}
	for _, repo := range w.Repositories {
		if repo.CategoryID == nil {
			continue
		}
		children[*repo.CategoryID]++
		if omitted[repo.ID] != "" {
			queue = append(queue, *repo.CategoryID)
		}
	}
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		children[id]--
		if children[id] != 0 || bound[id] != nil {
			continue
		}
		omitted[id] = "excluded-children"
		if parent := parents[id]; parent != nil {
			queue = append(queue, *parent)
		}
	}
	return omitted
}
func excludedError() error {
	return domain.Fail("PLAN_BLOCKED", "This project is excluded on this device. Include it again or review your selection.")
}
func policyChanged() error {
	return domain.Fail("PLAN_STALE", "Device exclusions changed. Review the current selection again.")
}

func (p placementPolicy) token() string {
	if p.Revision == "" {
		return "initial"
	}
	return p.Revision
}
func (p placementPolicy) describe(snapshot domain.Snapshot) DeviceExclusions {
	result := DeviceExclusions{Revision: p.token(), Projects: []excludedProject{}}
	for _, w := range snapshot.Catalog.Workspaces {
		_, local := snapshot.Find(w.ID)
		omitted := p.omitted(&w, local)
		if len(omitted) == 0 {
			continue
		}
		paths := domain.WorkspacePaths(w)
		for _, repo := range w.Repositories {
			if reason := omitted[repo.ID]; reason != "" {
				result.Projects = append(result.Projects, excludedProject{exclusion{w.ID, repo.ID}, w.Name, paths[repo.ID], reason})
			}
		}
	}
	return result
}

func (s *Store) Exclusions(ctx context.Context) (DeviceExclusions, error) {
	var out DeviceExclusions
	err := s.locked(ctx, false, func(root *os.Root) error {
		view, err := s.loadBase(root, false)
		if err != nil {
			return err
		}
		p, err := readPolicy(root, view.Snapshot.Local.DeviceID)
		if err != nil {
			return err
		}
		out = p.describe(view.Snapshot)
		return nil
	})
	return out, err
}

func (s *Store) SetExclusion(ctx context.Context, workspace, repo, expected string, exclude bool) (DeviceExclusions, error) {
	var out DeviceExclusions
	err := s.locked(ctx, true, func(root *os.Root) error {
		view, err := s.loadBase(root, false)
		if err != nil {
			return err
		}
		w, local := view.Snapshot.Find(workspace)
		if w == nil || editRepo(w, repo) == nil {
			return domain.Fail("RESOURCE_NOT_FOUND", "Select a catalog repository in this workspace.")
		}
		p, err := readPolicy(root, view.Snapshot.Local.DeviceID)
		if err != nil {
			return err
		}
		if p.token() != expected {
			return policyChanged()
		}
		if exclude && local != nil && binding(local, repo) != nil {
			return domain.Fail("PLAN_BLOCKED", "Review local checkout removal separately before excluding a linked project.")
		}
		if err = s.guardOperations(root, workspace); err != nil {
			return err
		}
		key := exclusion{workspace, repo}
		i := slices.Index(p.Excluded, key)
		if (i >= 0) != exclude {
			if exclude {
				p.Excluded = append(p.Excluded, key)
			} else {
				p.Excluded = slices.Delete(p.Excluded, i, i+1)
			}
			// A fresh nonce invalidates approvals even after an exclude/include cycle.
			p.Revision = domain.Hash([]any{p, domain.ID("req")})
			raw, err := domain.Encode(p)
			if err != nil {
				return err
			}
			if _, err = domain.Parse(raw); err != nil {
				return err
			}
			if err = atomic(root, policyFile, raw); err != nil {
				return err
			}
		}
		out = p.describe(view.Snapshot)
		return nil
	})
	return out, err
}
