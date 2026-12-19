package storage

import (
	"context"
	"path/filepath"
	"slices"
	"testing"

	"warigari/internal/adapters/gitclient"
	"warigari/internal/domain"
)

func TestRestoreRevisionProbeFailureStopsCheckout(t *testing.T) {
	s, root, _, _ := gitWorkspace(t)
	dir := filepath.Join(root, "project")
	ctx := t.Context()
	branch := gitFixture(t, dir, "rev-parse", "HEAD")
	gitFixture(t, dir, "commit", "--allow-empty", "-m", "different tag target")
	tag := gitFixture(t, dir, "rev-parse", "HEAD")
	gitFixture(t, dir, "tag", "release")
	gitFixture(t, dir, "update-ref", "refs/remotes/origin/release", branch)
	_, err := s.resolveRestoreRevision(ctx, dir, "release")
	requireCode(t, err, "BINDING_AMBIGUOUS")

	for _, tc := range []struct{ revision, probe, code string }{
		{"release", "refs/remotes/origin/release", "CANCELLED"},
		{"release", "refs/tags/release", "GIT_FAILED"},
		{tag, tag, "DEPENDENCY_MISSING"},
	} {
		t.Run(tc.probe, func(t *testing.T) {
			s.Git = &gitclient.Client{Run: func(ctx context.Context, tool, cwd string, args ...string) ([]byte, error) {
				if slices.Contains(args, tc.probe+"^{commit}") {
					return nil, domain.Fail(tc.code, "Revision probe failed.")
				}
				if slices.Contains(args, "checkout") {
					t.Fatal("checkout attempted after an incomplete revision check")
				}
				return gitclient.Execute(ctx, tool, cwd, args...)
			}}
			requireCode(t, s.checkoutRestoreRevision(ctx, dir, tc.revision), tc.code)
		})
	}

	s.Git = gitclient.New()
	gitFixture(t, dir, "update-ref", "-d", "refs/remotes/origin/release")
	if got, err := s.resolveRestoreRevision(ctx, dir, "release"); err != nil || got != tag {
		t.Fatalf("tag without a matching branch: %q %v", got, err)
	}
	if got, err := s.resolveRestoreRevision(ctx, dir, "main"); err != nil || got != branch {
		t.Fatalf("branch without a matching tag: %q %v", got, err)
	}
}
