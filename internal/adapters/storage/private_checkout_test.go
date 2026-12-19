package storage

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"warigari/internal/adapters/gitclient"
	"warigari/internal/domain"
)

func TestPrivateCheckoutReview(t *testing.T) {
	store, _, ws, id, bare := handoffFixture(t)
	ctx := t.Context()
	var backup string
	if err := store.locked(ctx, true, func(root *os.Root) error {
		raw, err := read(root, "state.json")
		if err != nil {
			return err
		}
		backup = filepath.Base(snapshotName(domain.Digest(raw)))
		return store.backup(root, raw)
	}); err != nil {
		t.Fatal(err)
	}
	args, err := store.BackupMetadata(ctx, backup, ws, id)
	if err != nil || args["repositoryId"] != id || len(args) != 3 {
		t.Fatal(args, err)
	}
	_, err = store.BackupMetadata(ctx, "../state.json", ws, id)
	requireCode(t, err, "INVALID_ARGUMENT")
	dest := filepath.Join(t.TempDir(), "checkout")
	host := "git.example.org"
	remote := "https://git.example.org/team/app.git"
	run := gitclient.New().Run
	store.Git = &gitclient.Client{Run: func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
		if slices.Contains(args, "--get-url") {
			return []byte(remote), nil
		}
		if pos := slices.Index(args, remote); pos >= 0 {
			args[pos] = bare
			args = append([]string{"-c", "protocol.file.allow=always"}, args...)
		}
		return run(ctx, tool, dir, args...)
	}}
	preview, err := store.PrivateCheckout(ctx, host, remote, dest, "")
	if err != nil || preview.Applied || preview.Review == "" {
		t.Fatal(preview, err)
	}
	// Git also matches the pattern HEAD at a slash boundary in other refs.
	gitFixture(t, bare, "tag", "release/HEAD")
	withTag, err := store.PrivateCheckout(ctx, host, remote, dest, "")
	if err != nil || withTag != preview {
		t.Fatalf("unrelated tag changed HEAD review: %+v %v", withTag, err)
	}
	_, err = store.PrivateCheckout(ctx, host, remote, dest, "wrong")
	requireCode(t, err, "PLAN_STALE")
	applied, err := store.PrivateCheckout(ctx, host, remote, dest, preview.Review)
	if err != nil || !applied.Applied || gitFixture(t, dest, "rev-parse", "HEAD") != preview.Commit {
		t.Fatal(applied, err)
	}
	_, err = store.PrivateCheckout(ctx, host, remote, dest, preview.Review)
	requireCode(t, err, "PATH_CONFLICT")

	gitFixture(t, bare, "symbolic-ref", "HEAD", "refs/heads/missing")
	_, err = store.PrivateCheckout(ctx, host, remote, filepath.Join(t.TempDir(), "missing"), "")
	requireCode(t, err, "GIT_FAILED")
}
