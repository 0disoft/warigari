package storage

import (
	"context"
	"os"
	"path/filepath"

	"warigari/internal/adapters/fileops"
	"warigari/internal/adapters/gitremote"
	"warigari/internal/domain"
)

const restoreManifestFormat = "warigari.restore-manifest"

type RestorePin struct {
	RepositoryID string `json:"repositoryId,omitempty"`
	PlacementID  string `json:"placementId,omitempty"`
	SourceID     string `json:"sourceId,omitempty"`
	Path         string `json:"path"`
	Remote       string `json:"remote"`
	Revision     string `json:"revision"`
	Transport    string `json:"transport,omitempty"`
}

func (pin RestorePin) matchesPlacement(repo domain.Repository) bool {
	return (pin.RepositoryID == "" || pin.RepositoryID == repo.ID) &&
		(pin.PlacementID == "" || pin.PlacementID == repo.ID) &&
		(pin.SourceID == "" || (repo.Source != nil && pin.SourceID == repo.Source.ID))
}

type RestoreManifest struct {
	Format  string       `json:"format"`
	Version int          `json:"schemaVersion"`
	Entries []RestorePin `json:"entries"`
}

type PinnedRestoreRow struct {
	boundCheckout *SavedRestoreCheckout
	problem       *domain.Diagnostic
	RestorePin
	// CurrentHead may describe an alternative checkout offered for review.
	targetHead  string
	Action      string                 `json:"action"`
	CurrentHead string                 `json:"currentHead,omitempty"`
	ActualPath  string                 `json:"actualPath,omitempty"`
	Checkouts   []SavedRestoreCheckout `json:"checkouts,omitempty"`
	CanClone    bool                   `json:"canClone,omitempty"`
}

func (s *Store) ReviewPinnedRestore(ctx context.Context, workspaceID string, manifest RestoreManifest) ([]PinnedRestoreRow, error) {
	if err := s.Validator.CheckTyped("restore-manifest", manifest, nil); err != nil {
		return nil, err
	}
	view, _, err := s.loadRestoreReview(ctx, workspaceID, "")
	if err != nil {
		return nil, err
	}
	if manifest.Version == 2 && view.Snapshot.Catalog.Version != 2 {
		return nil, domain.Fail("SCHEMA_UNSUPPORTED", "Use a version 2 catalog to restore placements pinned by source ID.")
	}
	w, local := view.Snapshot.Find(workspaceID)
	root, err := restoreRoot(local, s.Directory)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	data, err := os.OpenRoot(s.Directory)
	if err != nil {
		return nil, err
	}
	defer data.Close()
	policy, err := s.policy(view)
	if err != nil {
		return nil, err
	}
	omit := policy.omitted(w, local)
	paths := domain.WorkspacePaths(*w)
	index := make(map[string]domain.Repository, len(w.Repositories))
	for _, repo := range w.Repositories {
		index[domain.Fold(paths[repo.ID])] = repo
	}
	rows := make([]PinnedRestoreRow, 0, len(manifest.Entries))
	pins := map[string]int{}
	seen := map[string]bool{}
	var ids []string
	for _, entry := range manifest.Entries {
		folded := domain.Fold(entry.Path)
		if fileops.Relative(entry.Path, false) != nil || entry.Remote == "" || canonicalRestoreRemote(entry.Remote) != entry.Remote || seen[folded] || (entry.Revision != "" && !validRestoreRevision(entry.Revision)) {
			return nil, domain.Fail("SCHEMA_INVALID", "Use unique portable paths and valid Git revisions in the restore manifest.")
		}
		seen[folded] = true
		row := PinnedRestoreRow{RestorePin: entry, Action: "missing-entry"}
		repo, ok := index[folded]
		if ok && omit[repo.ID] != "" {
			return nil, excludedError()
		}
		if ok {
			source, err := repositorySource(data, repo)
			if err != nil && gitProblem(err).Code != "PLAN_BLOCKED" {
				return nil, err
			}
			switch {
			case err != nil || entry.Remote != gitremote.ProjectKey(source.Origin) || !entry.matchesPlacement(repo):
				row.Action = "identity-conflict"
			default:
				row.RepositoryID = repo.ID
				pins[repo.ID] = len(rows)
				ids = append(ids, repo.ID)
			}
		}
		rows = append(rows, row)
	}
	if len(ids) == 0 {
		return rows, nil
	}

	review, err := s.ReviewRestore(ctx, workspaceID, "", ids)
	if err != nil {
		return nil, err
	}
	if review.CatalogRevision != view.Snapshot.CatalogRevision() || review.LocalRevision != view.Snapshot.Local.Revision {
		return nil, domain.Fail("PLAN_STALE", "The catalog or local bindings changed during revision review.")
	}
	for _, project := range review.Projects {
		row := &rows[pins[project.ID]]
		row.ActualPath = project.ActualPath
		row.boundCheckout = project.boundCheckout
		row.problem = project.Problem
		if row.Revision == "" {
			switch {
			case project.Action == "connected":
				row.Action = "reuse"
			case len(review.Checkouts[project.CheckoutGroup]) != 0:
				row.Action = "bind"
				row.Checkouts = review.Checkouts[project.CheckoutGroup]
			case project.Action == "clone":
				row.Action = "clone"
			default:
				row.Action = "placement-review"
			}
			continue
		}
		if !restoreCommit.MatchString(row.Revision) {
			switch {
			case len(review.Checkouts[project.CheckoutGroup]) != 0 || project.ActualPath != "":
				row.Action = "unverified-revision"
			case project.Action == "clone":
				row.Action = "clone"
			default:
				row.Action = "placement-review"
			}
			continue
		}
		if project.Action == "connected" && project.ActualPath != "" {
			head, err := s.gitClient().Git(ctx, filepath.Join(root.Name(), filepath.FromSlash(project.ActualPath)), "rev-parse", "--verify", "HEAD")
			if err != nil {
				return nil, err
			}
			row.CurrentHead = string(head)
			if row.ActualPath == row.Path {
				row.targetHead = row.CurrentHead
			}
			if row.CurrentHead == row.Revision {
				row.Action = "reuse"
			} else {
				row.Action = "revision-conflict"
			}
			continue
		}
		for _, candidate := range review.Checkouts[project.CheckoutGroup] {
			verified := (candidate.head == row.Revision || candidate.Path == row.Path) && verifiedRestoreDirectory(ctx, root, candidate.Path, candidate.DirectoryIdentity)
			if verified && candidate.Path == row.Path {
				row.targetHead = candidate.head
			}
			if candidate.head == row.Revision && verified {
				row.Checkouts = append(row.Checkouts, candidate)
			} else if row.CurrentHead == "" {
				row.CurrentHead, row.ActualPath = candidate.head, candidate.Path
			}
		}
		switch {
		case len(row.Checkouts) != 0:
			row.Action = "bind"
		case len(review.Checkouts[project.CheckoutGroup]) != 0:
			row.Action = "revision-conflict"
			row.CanClone = cloneDestinationMissing(root, row.Path) && project.ActualPath == ""
		case project.Action == "clone":
			row.Action = "clone"
		default:
			row.Action = "placement-review"
		}
	}
	if ctx.Err() != nil {
		return nil, domain.Fail("CANCELLED", "The restore review was cancelled.")
	}
	return rows, nil
}

func canonicalRestoreRemote(remote string) string {
	return gitremote.ProjectKey(gitremote.ParseKey(remote))
}
