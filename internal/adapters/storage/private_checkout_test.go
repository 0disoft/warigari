package storage

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"warigari/internal/adapters/gitclient"
	"warigari/internal/domain"
)

func TestPrivateCheckoutPreservesGitFailures(t *testing.T) {
	const remote = "https://git.example.org/team/app.git"
	for _, tc := range []struct{ step, code string }{
		{"--get-url", "DEPENDENCY_MISSING"},
		{"--exit-code", "NETWORK_FAILED"},
		{"clone", "CANCELLED"},
	} {
		t.Run(tc.code, func(t *testing.T) {
			store, _ := fixtureStore(t)
			dest := filepath.Join(t.TempDir(), "checkout")
			const message = "Git fixture stopped."
			store.Git = &gitclient.Client{Run: func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
				switch {
				case slices.Contains(args, tc.step):
					return nil, domain.Fail(tc.code, message)
				case slices.Contains(args, "--get-url"):
					return []byte(remote), nil
				case slices.Contains(args, "--exit-code"):
					return []byte(strings.Repeat("a", 40) + "\tHEAD"), nil
				default:
					t.Fatalf("unexpected Git invocation: %v", args)
					return nil, nil
				}
			}}
			result, err := store.PrivateCheckout(t.Context(), "git.example.org", remote, dest, "")
			if tc.step == "clone" {
				if err != nil || result.Review == "" {
					t.Fatal(result, err)
				}
				result, err = store.PrivateCheckout(t.Context(), "git.example.org", remote, dest, result.Review)
			}
			requireCode(t, err, tc.code)
			if result.Applied || !strings.Contains(err.Error(), message) {
				t.Fatal(result, err)
			}
			if _, statErr := os.Lstat(dest); !os.IsNotExist(statErr) {
				t.Fatalf("unexpected destination after failure: %v", statErr)
			}
			if tc.step == "clone" {
				entries, readErr := os.ReadDir(filepath.Dir(dest))
				if readErr != nil || len(entries) != 1 || !entries[0].IsDir() || !strings.Contains(err.Error(), entries[0].Name()) {
					t.Fatalf("missing staging folder or recovery hint: %v %v %v", entries, readErr, err)
				}
			}
		})
	}
}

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
