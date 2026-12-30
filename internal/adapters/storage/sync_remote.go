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
	"warigari/internal/domain"
)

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

// Report presence separately so an empty blob still reaches schema validation.
func (s *Store) readCatalogBlob(ctx context.Context, cache, head, name, invalidEntry string) ([]byte, bool, error) {
	if head == "" {
		return nil, false, nil
	}
	client := s.gitClient()
	entry, err := client.CatalogGit(ctx, cache, "ls-tree", head, "--", name)
	if err != nil || len(entry) == 0 {
		return nil, false, err
	}
	fields := strings.Fields(string(entry))
	if len(fields) != 4 || fields[0] != "100644" || fields[1] != "blob" || fields[3] != name || !objectID.MatchString(fields[2]) {
		return nil, false, domain.Fail("SCHEMA_INVALID", invalidEntry)
	}
	raw, err := client.CatalogGit(ctx, cache, "cat-file", "blob", fields[2])
	return raw, true, err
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
		// ls-remote separates the object ID and literal ref with a tab.
		// Unicode whitespace is valid inside a ref, including at the end.
		oid, ref, ok := strings.Cut(strings.TrimSuffix(line, "\r"), "\t")
		if ok && ref == "refs/heads/"+c.Branch {
			head = oid
			break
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
	raw, present, e := s.readCatalogBlob(ctx, cache, head, "catalog.json",
		"catalog.json must be one ordinary non-executable blob; existing remote content was preserved.")
	if e != nil {
		return "", empty, false, e
	}
	if !present {
		return head, empty, false, nil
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
