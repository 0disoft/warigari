package storage

import (
	"context"
	"os"
	"path/filepath"
	"strings"

	"warigari/internal/adapters/fileops"
	"warigari/internal/adapters/gitremote"
	"warigari/internal/domain"
)

const restoreManifestFormat = "warigari.restore-manifest"

type RestorePin struct {
	RepositoryID string `json:"repositoryId,omitempty"`
	Path         string `json:"path"`
	Remote       string `json:"remote"`
	Revision     string `json:"revision"`
	Transport    string `json:"transport,omitempty"`
}

type RestoreManifest struct {
	Format  string       `json:"format"`
	Version int          `json:"schemaVersion"`
	Entries []RestorePin `json:"entries"`
}

type PinnedRestoreRow struct {
	RestorePin
	Action      string                 `json:"action"`
	CurrentHead string                 `json:"currentHead,omitempty"`
	ActualPath  string                 `json:"actualPath,omitempty"`
	Checkouts   []SavedRestoreCheckout `json:"checkouts,omitempty"`
	CanClone    bool                   `json:"canClone,omitempty"`
}

func (s *Store) CaptureRestoreManifest(ctx context.Context, workspaceID string, ids []string) (RestoreManifest, error) {
	result := RestoreManifest{Format: restoreManifestFormat, Version: 1, Entries: []RestorePin{}}
	view, _, err := s.loadRestoreReview(ctx, workspaceID, "")
	if err != nil {
		return result, err
	}
	w, local := view.Snapshot.Find(workspaceID)
	paths, bindings := domain.WorkspacePaths(*w), bindingsByID(local)
	root, err := restoreRoot(local, s.Directory)
	if err != nil {
		return result, err
	}
	defer root.Close()
	data, err := os.OpenRoot(s.Directory)
	if err != nil {
		return result, err
	}
	defer data.Close()

	for _, id := range ids {
		repo := editRepo(w, id)
		bound := bindings[id]
		if repo == nil || bound == nil {
			return result, domain.Fail("BINDING_AMBIGUOUS", "Select bound repositories with verified checkouts to capture commits.")
		}
		gitlab, err := gitLabForRepository(data, *repo)
		if err != nil {
			return result, err
		}
		remote := gitremote.Key(repo.GitHub, gitlab)
		if remote == "" || !repositoryBindingVerified(ctx, root, bound, *repo, gitlab, &s.restoreGitConfig) {
			return result, domain.Fail("BINDING_AMBIGUOUS", "A selected checkout or its remote could not be verified.")
		}
		directory := filepath.Join(root.Name(), filepath.FromSlash(bound.ActualPath))
		head, err := s.gitClient().Git(ctx, directory, "rev-parse", "--verify", "HEAD")
		if err != nil {
			return result, err
		}
		if !restoreCommit.Match(head) {
			return result, domain.Fail("GIT_FAILED", "A selected checkout has no complete commit identity.")
		}
		if err := s.verifyRemoteCommit(ctx, directory, gitremote.CloneURL(repo.GitHub, gitlab, "https"), string(head)); err != nil {
			return result, err
		}
		if err := s.verifyCheckoutCommit(ctx, root, bound.ActualPath, string(head)); err != nil {
			return result, err
		}
		result.Entries = append(result.Entries, RestorePin{RepositoryID: id, Path: paths[id], Remote: remote, Revision: string(head)})
	}
	current, _, err := s.loadRestoreReview(ctx, workspaceID, "")
	if err != nil {
		return result, err
	}
	if current.Snapshot.CatalogRevision() != view.Snapshot.CatalogRevision() || current.Snapshot.Local.Revision != view.Snapshot.Local.Revision {
		return result, domain.Fail("PLAN_STALE", "The workspace changed while capturing restore commits.")
	}
	return result, nil
}

func (s *Store) verifyRemoteCommit(ctx context.Context, directory, url, head string) error {
	git := s.gitClient()
	advertised, err := git.Git(ctx, directory, "ls-remote", "--heads", "--tags", "--", url)
	if err != nil {
		return err
	}
	seen := map[string]bool{}
	for line := range strings.SplitSeq(string(advertised), "\n") {
		tip, _, ok := strings.Cut(line, "\t")
		if ok && tip == head {
			return nil
		}
		if ok && restoreCommit.MatchString(tip) && !seen[tip] {
			seen[tip] = true
		}
	}
	known, err := git.Git(ctx, directory, "for-each-ref", "--contains="+head, "--format=%(objectname)", "refs/remotes", "refs/tags")
	if err != nil {
		return err
	}
	for _, tip := range strings.Fields(string(known)) {
		if seen[tip] {
			return nil
		}
	}
	return domain.Fail("RESOURCE_NOT_FOUND", "The commit could not be verified in an advertised branch or tag. Fetch the registered remote and review its published history.")
}

func (s *Store) ReviewPinnedRestore(ctx context.Context, workspaceID string, manifest RestoreManifest) ([]PinnedRestoreRow, error) {
	if manifest.Format != restoreManifestFormat || manifest.Version != 1 || len(manifest.Entries) < 1 || len(manifest.Entries) > gitPlanTargetLimit {
		return nil, domain.Fail("SCHEMA_INVALID", "Choose a version 1 restore manifest with up to 128 entries.")
	}
	view, _, err := s.loadRestoreReview(ctx, workspaceID, "")
	if err != nil {
		return nil, err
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
		if ok {
			gitlab, err := gitLabForRepository(data, repo)
			if err != nil {
				return nil, err
			}
			switch {
			case entry.Remote != gitremote.Key(repo.GitHub, gitlab) || (entry.RepositoryID != "" && entry.RepositoryID != repo.ID):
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
			if row.CurrentHead == row.Revision {
				row.Action = "reuse"
			} else {
				row.Action = "revision-conflict"
			}
			continue
		}
		for _, candidate := range review.Checkouts[project.CheckoutGroup] {
			if candidate.head == row.Revision && verifiedRestoreDirectory(ctx, root, candidate.Path, candidate.DirectoryIdentity) {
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
	if strings.HasPrefix(remote, "github.com/") {
		return gitremote.Key(gitremote.GitHubIdentity("https://"+remote), "")
	}
	if project, ok := strings.CutPrefix(remote, "gitlab.com/"); ok && gitremote.GitLabProject(project) {
		return gitremote.Key(nil, strings.ToLower(project))
	}
	return ""
}
