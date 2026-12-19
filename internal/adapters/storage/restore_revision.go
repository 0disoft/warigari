package storage

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"

	"warigari/internal/adapters/fileops"
	"warigari/internal/adapters/gitremote"
	"warigari/internal/domain"
)

func restoreCloneSourceMatches(repo *domain.Repository, args map[string]any) bool {
	id := argString(args, "expectedSourceId")
	upstream := argString(args, "expectedUpstream")
	if id == "" {
		return upstream == ""
	}
	return repo != nil && repo.Source != nil && repo.Source.ID == id &&
		(upstream == "" || gitremote.ProjectKey(repo.Source.Upstream) == upstream)
}

var restoreCommit = regexp.MustCompile(`^(?:[a-f0-9]{40}|[a-f0-9]{64})$`)
var restoreRef = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_./-]{0,254}$`)

func validRestoreRevision(revision string) bool {
	return restoreCommit.MatchString(revision) || (restoreRef.MatchString(revision) &&
		!strings.Contains(revision, "..") && !strings.Contains(revision, "//") &&
		!strings.HasSuffix(revision, "/") && !strings.HasSuffix(revision, "."))
}

func pinnedClonePath(args map[string]any, desired string) string {
	if name := argString(args, "alternateName"); name != "" && desired != "" {
		return path.Join(path.Dir(desired), name)
	}
	return desired
}

func alternateCloneAvailable(local *domain.LocalWorkspace, paths map[string]string, destination string) error {
	for _, desired := range paths {
		if domain.Fold(desired) == domain.Fold(destination) {
			return domain.Fail("PATH_CONFLICT", "The alternate checkout name is already reserved by the catalog.")
		}
	}
	for _, binding := range local.Bindings {
		if domain.Fold(binding.ActualPath) == domain.Fold(destination) {
			return domain.Fail("PATH_CONFLICT", "The alternate checkout path is already bound.")
		}
	}
	return nil
}

func (s *Store) checkoutRestoreRevision(ctx context.Context, directory, revision string) error {
	commit, err := s.resolveRestoreRevision(ctx, directory, revision)
	if err != nil {
		return err
	}
	if _, err := s.gitClient().Git(ctx, directory, "checkout", "--detach", commit, "--"); err != nil {
		return err
	}
	return s.verifyCheckoutCommit(ctx, nil, directory, commit)
}

// Resolve only an exact object or a named branch/tag provided by the clone remote.
func (s *Store) resolveRestoreRevision(ctx context.Context, directory, revision string) (string, error) {
	if !validRestoreRevision(revision) {
		return "", domain.Fail("INVALID_ARGUMENT", "Use a full commit hash or an ordinary Git branch or tag name.")
	}
	git := s.gitClient()
	probe := func(ref string) (string, error) {
		object, err := git.Git(ctx, directory, "rev-parse", "--verify", "--quiet", "--end-of-options", ref+"^{commit}")
		if ctx.Err() != nil {
			return "", domain.Fail("CANCELLED", "The revision check was cancelled.")
		}
		if gitProblemCode(err) == "RESOURCE_NOT_FOUND" {
			return "", nil
		}
		if err != nil {
			return "", err
		}
		if !restoreCommit.Match(object) {
			return "", domain.Fail("GIT_FAILED", "Git returned an invalid commit ID.")
		}
		return string(object), nil
	}
	switch {
	case restoreCommit.MatchString(revision):
		object, err := probe(revision)
		if err != nil {
			return "", err
		}
		if object == revision {
			return revision, nil
		}
	default:
		branch, tag := "refs/remotes/origin/"+revision, "refs/tags/"+revision
		if name, ok := strings.CutPrefix(revision, "refs/heads/"); ok {
			branch, tag = "refs/remotes/origin/"+name, ""
		} else if strings.HasPrefix(revision, "refs/tags/") {
			branch, tag = "", revision
		}
		var resolved string
		for _, ref := range []string{branch, tag} {
			if ref == "" || ref == "refs/remotes/origin/HEAD" {
				continue
			}
			object, err := probe(ref)
			if err != nil {
				return "", err
			}
			if object == "" {
				continue
			}
			if resolved != "" && resolved != object {
				return "", domain.Fail("BINDING_AMBIGUOUS", "A branch and tag share this name. Choose an explicit ref or commit.")
			}
			resolved = object
		}
		if resolved != "" {
			return resolved, nil
		}
	}
	return "", domain.Fail("RESOURCE_NOT_FOUND", "The requested commit, branch, or tag was not available from the clone remote.")
}

func (s *Store) verifyRestoredRevision(ctx context.Context, directory, revision string) error {
	commit, err := s.resolveRestoreRevision(ctx, directory, revision)
	if err != nil {
		return err
	}
	return s.verifyCheckoutCommit(ctx, nil, directory, commit)
}

func (s *Store) verifyCheckoutCommit(ctx context.Context, root *os.Root, location, commit string) error {
	directory := location
	if root != nil {
		directory = filepath.Join(root.Name(), filepath.FromSlash(location))
	}
	observed, err := s.gitClient().Git(ctx, directory, "rev-parse", "--verify", "HEAD")
	if ctx.Err() != nil {
		return domain.Fail("CANCELLED", "The checkout revision check was cancelled.")
	}
	if err != nil || string(observed) != commit {
		return domain.Fail("PLAN_STALE", "The checkout is no longer at the required commit. Existing files were preserved.")
	}
	return nil
}

func cloneDestinationMissing(root *os.Root, location string) bool {
	_, err := root.Lstat(filepath.FromSlash(location))
	return errors.Is(err, os.ErrNotExist)
}

func restoreRoot(local *domain.LocalWorkspace, directory string) (*os.Root, error) {
	canonical, _, err := VerifyRoot(local.Root, directory, nil)
	if err != nil {
		return nil, err
	}
	return os.OpenRoot(canonical)
}

func verifiedRestoreDirectory(ctx context.Context, root *os.Root, candidate, identity string) bool {
	if ctx.Err() != nil {
		return false
	}
	actual, err := fileops.ID(root, candidate)
	return err == nil && domain.Digest([]byte(actual)) == identity
}
