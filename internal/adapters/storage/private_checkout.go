package storage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"warigari/internal/adapters/fileops"
	"warigari/internal/adapters/gitremote"
	"warigari/internal/domain"
)

type PrivateCheckout struct {
	URL         string `json:"url"`
	Destination string `json:"destination"`
	Commit      string `json:"commit"`
	Review      string `json:"review"`
	Applied     bool   `json:"applied"`
}

// Private checkouts stay device-local. Publishing a new folder must never
// reinterpret a shared catalog identity or assign an existing binding.
func (s *Store) PrivateCheckout(ctx context.Context, host, url, dest, expected string) (PrivateCheckout, error) {
	var out PrivateCheckout
	name := filepath.Base(dest)
	if !gitremote.PrivateHTTPS(host, url) || !filepath.IsAbs(dest) || filepath.Clean(dest) != dest || domain.PortableName(name) != nil || fileops.Relative(name, false) != nil {
		return out, domain.Fail("INVALID_ARGUMENT", "Supply a credential-free HTTPS project URL, matching host and new absolute folder.")
	}
	parent, identity, err := VerifyRoot(filepath.Dir(dest), s.Directory, nil)
	if err != nil {
		return out, err
	}
	root, err := os.OpenRoot(parent)
	if err != nil {
		return out, err
	}
	defer root.Close()
	if _, err = root.Lstat(name); !errors.Is(err, os.ErrNotExist) {
		return out, domain.Fail("PATH_CONFLICT", "Choose an unoccupied project folder.")
	}
	git := func(dir string, args ...string) ([]byte, error) {
		return s.gitClient().Git(ctx, dir, append([]string{"-c", "http.followRedirects=false", "-c", "protocol.allow=never", "-c", "protocol.https.allow=always"}, args...)...)
	}
	resolved, err := git(parent, "ls-remote", "--get-url", "--", url)
	if err != nil {
		return out, err
	}
	if string(resolved) != url {
		return out, domain.Fail("PLAN_BLOCKED", "Git must use the reviewed URL without rewriting it.")
	}
	ref, err := git(parent, "ls-remote", "--exit-code", "--", url, "HEAD")
	if err != nil {
		return out, err
	}
	// ls-remote also matches refs ending in /HEAD.
	var sha string
	for line := range strings.SplitSeq(string(ref), "\n") {
		if object, name, ok := strings.Cut(line, "\t"); ok && name == "HEAD" {
			sha = object
			break
		}
	}
	if !restoreCommit.MatchString(sha) {
		return out, domain.Fail("GIT_FAILED", "Could not verify the remote HEAD.")
	}
	out = PrivateCheckout{URL: url, Destination: filepath.Join(parent, name), Commit: sha}
	out.Review = domain.Hash([]any{out, identity})
	if expected == "" {
		return out, nil
	}
	if expected != out.Review {
		return out, domain.Fail("PLAN_STALE", "Review the current destination and remote HEAD.")
	}
	stage := ".warigari-" + domain.ID("op")
	if err = root.Mkdir(stage, 0700); err != nil {
		return out, err
	}
	id, err := fileops.ID(root, stage)
	if err != nil {
		return out, err
	}
	dir := filepath.Join(parent, stage)
	if _, err = git(dir, "clone", "--no-local", "--no-checkout", "--no-recurse-submodules", "--template=", "--", url, "."); err != nil {
		problem := gitProblem(err)
		return out, domain.Fail(problem.Code, problem.Message+" Staging folder preserved: "+stage)
	}
	if err = s.checkoutRestoreRevision(ctx, dir, sha); err != nil {
		return out, err
	}
	if !verifiedRestoreDirectory(ctx, root, stage, domain.Digest([]byte(id))) {
		return out, domain.Fail("PLAN_STALE", "Staging directory changed.")
	}
	if err = fileops.Move(root, stage, name, id); err != nil {
		return out, err
	}
	out.Applied = true
	return out, nil
}
