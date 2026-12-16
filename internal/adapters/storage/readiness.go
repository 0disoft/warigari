package storage

import (
	"context"
	"os"
	"path/filepath"
	"slices"

	"warigari/internal/domain"
)

type ProjectReadiness struct {
	ID           string              `json:"id"`
	Path         string              `json:"path"`
	State        string              `json:"state"`
	RemoteAccess string              `json:"remoteAccess"`
	Environment  *ProjectEnvironment `json:"environment,omitempty"`
}

type CredentialReadiness struct {
	Name  string `json:"name"`
	State string `json:"state"`
}

type Readiness struct {
	WorkspaceID string                `json:"workspaceId"`
	Root        string                `json:"root"`
	Tools       map[string]string     `json:"tools"`
	Projects    []ProjectReadiness    `json:"projects"`
	Credentials []CredentialReadiness `json:"credentials"`
}

// WorkspaceReadiness uses the saved selection when no explicit projects are supplied.
// Path checks run outside the metadata lock and only for the requested projects.
func (s *Store) WorkspaceReadiness(ctx context.Context, workspaceID string, ids, names []string, tools map[string]string, projectToolLookup func(string) (string, error)) (Readiness, error) {
	return s.WorkspaceReadinessWithVersions(ctx, workspaceID, ids, names, tools, projectToolLookup, nil)
}

func (s *Store) WorkspaceReadinessWithVersions(ctx context.Context, workspaceID string, ids, names []string, tools map[string]string,
	projectToolLookup func(string) (string, error), probe ToolVersionProbe) (Readiness, error) {
	report := Readiness{WorkspaceID: workspaceID, Root: "unlinked", Tools: tools,
		Projects: []ProjectReadiness{}, Credentials: []CredentialReadiness{}}
	for _, name := range names {
		if !vaultEntryNamePattern.MatchString(name) {
			return report, domain.Fail("INVALID_ARGUMENT", "Use the exact credential entry name, never its value.")
		}
	}
	var snapshot domain.Snapshot
	var selection []savedRestoreProject
	remotes := map[string]string{}
	repos := map[string]domain.Repository{}
	if err := s.locked(ctx, false, func(data *os.Root) error {
		view, err := s.loadBase(data, false)
		if err != nil {
			return err
		}
		snapshot = view.Snapshot
		workspace, _ := snapshot.Find(workspaceID)
		if workspace == nil {
			return domain.Fail("RESOURCE_NOT_FOUND", "The workspace was not found.")
		}
		for _, repo := range workspace.Repositories {
			repos[repo.ID] = repo
		}
		if len(ids) == 0 {
			saved, _, err := readRestoreSelection(data, "restore-projects-"+workspace.ID+".json", workspace.ID)
			if err != nil {
				return err
			}
			selection = saved.Projects
		} else {
			for _, id := range ids {
				if _, ok := repos[id]; !ok {
					return domain.Fail("RESOURCE_NOT_FOUND", "A selected repository was not found in this workspace.")
				}
				selection = append(selection, savedRestoreProject{ID: id})
			}
		}
		for _, item := range selection {
			if repo, ok := repos[item.ID]; ok {
				remotes[item.ID], err = gitLabForRepository(data, repo)
				if err != nil {
					return err
				}
			}
		}
		return nil
	}); err != nil {
		return report, err
	}

	workspace, local := snapshot.Find(workspaceID)
	paths, bindings := domain.WorkspacePaths(*workspace), bindingsByID(local)
	projectTools := projectToolCheck{cache: &s.declarations, lookup: projectToolLookup, found: map[string]string{}, probe: probe, versions: map[string]ToolVersionReadiness{}}
	var root *os.Root
	if local != nil && filepath.IsAbs(local.Root) {
		report.Root = "unavailable"
		if opened, err := os.OpenRoot(local.Root); err == nil {
			root = opened
			defer root.Close()
			report.Root = "available"
		}
	}
	var inspectBindings []*domain.Binding
	var positions []int
	for _, item := range selection {
		if ctx.Err() != nil {
			return report, domain.Fail("CANCELLED", "The readiness check was cancelled.")
		}
		row := ProjectReadiness{ID: item.ID, Path: paths[item.ID], State: "checkout-review", RemoteAccess: "unverified"}
		b := bindings[item.ID]
		switch {
		case row.Path == "":
			row.Path, row.State = item.Path, "catalog-missing"
		case root == nil:
			row.State = "root-unavailable"
		case tools["git"] != "available":
			row.State = "tool-missing"
		case repositoryBindingVerified(ctx, root, b, repos[item.ID], remotes[item.ID], &s.restoreGitConfig):
			row.Path, row.State = b.ActualPath, "ready"
			if projectToolLookup != nil {
				inspectBindings = append(inspectBindings, b)
				positions = append(positions, len(report.Projects))
			}
		}
		report.Projects = append(report.Projects, row)
	}
	for i, env := range projectTools.inspectMany(ctx, root, inspectBindings) {
		report.Projects[positions[i]].Environment = env
	}
	if ctx.Err() != nil {
		return report, domain.Fail("CANCELLED", "The readiness check was cancelled.")
	}
	names = slices.Clone(names)
	for _, row := range report.Projects {
		if row.Environment != nil {
			for _, name := range row.Environment.Names {
				if !slices.Contains(names, name) {
					names = append(names, name)
				}
			}
		}
	}
	if len(names) != 0 {
		report.Credentials = s.credentialReadiness(ctx, snapshot.Local.Sync, names)
	}
	if ctx.Err() != nil {
		return report, domain.Fail("CANCELLED", "The readiness check was cancelled.")
	}
	return report, nil
}

func (s *Store) credentialReadiness(ctx context.Context, sync *domain.Sync, names []string) []CredentialReadiness {
	rows := make([]CredentialReadiness, 0, len(names))
	for _, name := range names {
		rows = append(rows, CredentialReadiness{Name: name, State: "unavailable"})
	}
	if sync == nil {
		return rows
	}
	scope := vaultScope(*sync)
	if err := s.withStoreLock(ctx, false, ".vault-lock", func(root *os.Root) error {
		vault, err := loadVault(root, scope)
		if err != nil {
			return err
		}
		if len(vault.Document) == 0 {
			return nil
		}
		vault.keyring = newVaultKeyring(s.Directory, scope)
		key, err := vault.key(ctx, VaultRequest{Action: "list"})
		if err != nil {
			for i := range rows {
				rows[i].State = "locked"
			}
			return nil
		}
		defer clear(key)
		secrets, err := decodeVault(scope, key, vault.Document)
		if err != nil {
			return err
		}
		defer secrets.clear()
		for i := range rows {
			rows[i].State = "missing"
			if secrets.entry(rows[i].Name) != nil {
				rows[i].State = "available"
			}
		}
		return nil
	}); err != nil {
		for i := range rows {
			rows[i].State = "unavailable"
		}
	}
	return rows
}
