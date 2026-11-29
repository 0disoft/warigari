package storage

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"warigari/internal/domain"
)

type WorkspaceFolder struct {
	Path        string `json:"path"`
	HasContents bool   `json:"hasContents"`
	WriteAccess string `json:"writeAccess"`
}

func workspaceFolderRoots(snapshot domain.Snapshot, workspace string) ([]string, error) {
	if workspace != "" {
		if entry, _ := snapshot.Find(workspace); entry == nil {
			return nil, domain.Fail("RESOURCE_NOT_FOUND", "The selected workspace was not found.")
		}
	}
	roots := []string{}
	for _, local := range snapshot.Local.Workspaces {
		if local.WorkspaceID != workspace {
			roots = append(roots, local.Root)
		}
	}
	return roots, nil
}

func (s *Store) InspectWorkspaceFolder(ctx context.Context, workspace, path string) (WorkspaceFolder, error) {
	view, err := s.Load(ctx)
	if err != nil {
		return WorkspaceFolder{}, err
	}
	roots, err := workspaceFolderRoots(view.Snapshot, workspace)
	if err != nil {
		return WorkspaceFolder{}, err
	}
	path, _, err = VerifyRoot(path, s.Directory, roots)
	if err != nil {
		return WorkspaceFolder{}, err
	}
	file, err := os.Open(path)
	if err != nil {
		return WorkspaceFolder{}, domain.Fail("IO_FAILED", "The selected workspace folder cannot be opened.")
	}
	defer file.Close()
	names, err := file.Readdirnames(1)
	if err != nil && !errors.Is(err, io.EOF) {
		return WorkspaceFolder{}, domain.Fail("IO_FAILED", "The contents of the selected workspace folder cannot be checked.")
	}
	return WorkspaceFolder{path, len(names) != 0, workspaceFolderWriteAccess(path)}, nil
}

func (s *Store) CreateWorkspaceFolder(ctx context.Context, workspace, parent, name string) (WorkspaceFolder, error) {
	if err := domain.PortableName(name); err != nil {
		return WorkspaceFolder{}, err
	}
	if !filepath.IsAbs(parent) {
		return WorkspaceFolder{}, domain.Fail("PATH_INVALID", "Choose an existing absolute parent folder.")
	}
	var result WorkspaceFolder
	err := s.locked(ctx, true, func(data *os.Root) error {
		view, err := s.load(data, true)
		if err != nil {
			return err
		}
		roots, err := workspaceFolderRoots(view.Snapshot, workspace)
		if err != nil {
			return err
		}
		canonicalParent, err := filepath.EvalSymlinks(filepath.Clean(parent))
		if err != nil {
			return domain.Fail("PATH_INVALID", "The parent folder cannot be resolved.")
		}
		canonicalData, err := resolveFuturePath(s.Directory)
		if err != nil {
			return domain.Fail("PATH_INVALID", "The application storage folder cannot be resolved.")
		}
		destination := filepath.Join(canonicalParent, name)
		for _, existing := range append(roots, canonicalData) {
			info, err := os.Stat(existing)
			if overlaps(destination, existing) || (err == nil && sameAncestor(canonicalParent, info)) {
				return domain.Fail("PATH_CONFLICT", "The new folder would overlap a workspace or application storage.")
			}
		}
		root, err := os.OpenRoot(canonicalParent)
		if err != nil {
			return domain.Fail("PATH_INVALID", "The parent must be an accessible folder.")
		}
		defer root.Close()
		if err := ctx.Err(); err != nil {
			return domain.Fail("CANCELLED", "Folder creation was cancelled.")
		}
		if err := root.Mkdir(name, 0755); err != nil {
			if errors.Is(err, os.ErrExist) {
				return domain.Fail("PATH_CONFLICT", "A file or folder already uses that name.")
			}
			return domain.Fail("IO_FAILED", "The new workspace folder could not be created.")
		}
		result = WorkspaceFolder{destination, false, workspaceFolderWriteAccess(destination)}
		return nil
	})
	return result, err
}
