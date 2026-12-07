package storage

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	syncatomic "sync/atomic"
	"testing"
	"time"

	"warigari/internal/adapters/fileops"
	"warigari/internal/adapters/gitclient"
	"warigari/internal/domain"
)

func TestRestoreCaptureCoalescesFiftyGitSSHChecksAndKeepsPerProjectResults(t *testing.T) {
	ctx := t.Context()
	store, root, workspace, _ := gitWorkspace(t)
	template := filepath.Join(root, "project")
	head := gitFixture(t, template, "rev-parse", "HEAD")
	const canonical = "https://github.com/fixture/template.git"
	gitFixture(t, template, "remote", "set-url", "origin", canonical)
	config, err := os.ReadFile(filepath.Join(template, ".git", "config"))
	if err != nil {
		t.Fatal(err)
	}
	opened, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	defer opened.Close()

	var ids []string
	var repos []domain.Repository
	var bindings []domain.Binding
	for i := range 50 {
		name, remote := fmt.Sprintf("project-%02d", i), fmt.Sprintf("remote-%d", i%8)
		destination := filepath.Join(root, name)
		if err := os.CopyFS(destination, os.DirFS(template)); err != nil {
			t.Fatal(err)
		}
		replaced := strings.ReplaceAll(string(config), canonical, "https://github.com/fixture/"+remote+".git")
		if err := os.WriteFile(filepath.Join(destination, ".git", "config"), []byte(replaced), 0600); err != nil {
			t.Fatal(err)
		}
		identity, err := fileops.ID(opened, name)
		if err != nil {
			t.Fatal(err)
		}
		digest := domain.Digest([]byte(identity))
		id := domain.ID("repo")
		ids = append(ids, id)
		repos = append(repos, domain.Repository{ID: id, DirectoryName: name,
			GitHub: &domain.GitHub{Host: "github.com", Owner: "fixture", Name: remote}})
		bindings = append(bindings, domain.Binding{EntityID: id, Kind: "repository", ActualPath: name, DirectoryIdentity: &digest})
	}
	if err := store.locked(ctx, true, func(data *os.Root) error {
		view, err := store.loadBase(data, true)
		if err != nil {
			return err
		}
		next := domain.Clone(view.Snapshot)
		w, local := next.Find(workspace)
		w.Repositories = repos
		local.Bindings = bindings
		return store.commit(data, view, next)
	}); err != nil {
		t.Fatal(err)
	}

	var calls, running, peak syncatomic.Int32
	store.Git = &gitclient.Client{Run: func(_ context.Context, tool, dir string, args ...string) ([]byte, error) {
		switch {
		case args[len(args)-1] == "HEAD":
			return []byte(head), nil
		case strings.Contains(strings.Join(args, " "), "ls-remote --heads --tags"):
			calls.Add(1)
			current := running.Add(1)
			for old := peak.Load(); current > old && !peak.CompareAndSwap(old, current); old = peak.Load() {
			}
			defer running.Add(-1)
			time.Sleep(35 * time.Millisecond)
			url := args[len(args)-1]
			if tool != "git" || dir != store.Directory || !strings.HasPrefix(url, "git@github.com:fixture/") {
				return nil, domain.Fail("INVALID_ARGUMENT", "The probe must use the selected SSH remote outside the checkout.")
			}
			if strings.HasSuffix(url, "remote-7.git") {
				return nil, domain.Fail("AUTH_REQUIRED", "The last remote requires authentication.")
			}
			return []byte(head + "\trefs/heads/main"), nil
		default:
			return nil, domain.Fail("GIT_FAILED", "Unexpected fixture Git invocation.")
		}
	}}
	start := time.Now()
	report, err := store.CaptureRestore(ctx, workspace, ids, "ssh")
	elapsed := time.Since(start)
	if err != nil || report.Transport != "ssh" || len(report.Projects) != 50 || len(report.Manifest.Entries) != 44 {
		t.Fatalf("capture: %d rows, %d verified commits: %v", len(report.Projects), len(report.Manifest.Entries), err)
	}
	if calls.Load() != 8 || peak.Load() < 2 || peak.Load() > restoreProbeWorkers {
		t.Fatalf("unexpected remote workload: %d calls, %d active", calls.Load(), peak.Load())
	}
	for i, row := range report.Projects {
		if row.RepositoryID != ids[i] || row.Path != repos[i].DirectoryName {
			t.Fatalf("capture order changed at row %d: %+v", i, row)
		}
		if i%8 == 7 {
			if row.State != "unverified" || row.Problem == nil || row.Problem.Code != "AUTH_REQUIRED" {
				t.Fatalf("missing authentication outcome at row %d: %+v", i, row)
			}
		} else if row.State != "verified" || row.Problem != nil {
			t.Fatalf("verified row %d has an unexpected problem: %+v", i, row)
		}
	}
	for _, pin := range report.Manifest.Entries {
		if pin.Transport != "ssh" || pin.Revision != head {
			t.Fatalf("incorrect SSH pin: %+v", pin)
		}
	}
	if err := store.Validator.CheckTyped("workspace-restore-capture", report, nil); err != nil {
		t.Fatal(err)
	}
	t.Logf("50 repositories: %d remote advertisements, peak %d, capture %s (fixture transport)", calls.Load(), peak.Load(), elapsed.Round(time.Millisecond))
}
