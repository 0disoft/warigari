package storage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"warigari/internal/adapters/fileops"
	"warigari/internal/adapters/gitclient"
	"warigari/internal/domain"
)

func TestPublishReviewSkipsLargeGitIgnoredTrees(t *testing.T) {
	rootPath := t.TempDir()
	project := filepath.Join(rootPath, "project")
	if err := os.MkdirAll(filepath.Join(project, "generated"), 0700); err != nil {
		t.Fatal(err)
	}
	for i := range 20001 {
		if err := os.WriteFile(filepath.Join(project, "generated", fmt.Sprintf("file-%05d", i)), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for name, content := range map[string]string{".gitignore": "generated/\n", "README.md": "review me", ".env": "excluded fixture"} {
		if err := os.WriteFile(filepath.Join(project, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	s := &Store{}
	ctx := context.Background()
	candidates, err := s.publishCandidates(ctx, rootPath, "project")
	if err != nil || len(candidates) != 3 {
		t.Fatalf("ignored paths reached candidate review: %v, %v", candidates, err)
	}
	files, err := publishFiles(ctx, root, "project", candidates)
	if err != nil || len(files) != 2 || files[0].Path != ".gitignore" || files[1].Path != "README.md" {
		t.Fatalf("unexpected reviewed files: %v, %v", files, err)
	}
	gitFixture(t, project, "init", "--template=", "nested")
	if err := os.WriteFile(filepath.Join(project, "nested", "data"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	candidates, err = s.publishCandidates(ctx, rootPath, "project")
	if err != nil {
		t.Fatal(err)
	}
	_, err = publishFiles(ctx, root, "project", candidates)
	requireCode(t, err, "GIT_STRUCTURE_UNSUPPORTED")
}

func TestPublishResumesAfterLosingInitializationCheckpoint(t *testing.T) {
	ctx := context.Background()
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.Mkdir("example", 0700); err != nil {
		t.Fatal(err)
	}
	identity, err := fileops.ID(root, "example")
	if err != nil {
		t.Fatal(err)
	}
	p := PublishProject{Path: "example", FolderIdentity: identity, Account: "developer", Stage: "initialize"}
	legacy := p
	saved := p
	initCalls := 0
	s := &Store{Git: &gitclient.Client{Run: func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
		if tool == "gh" && args[0] == "auth" {
			return []byte(`{"hosts":{"github.com":[{"login":"developer","active":true,"state":"success"}]}}`), nil
		}
		if tool != "git" || !slices.Contains(args, "init") {
			return nil, fmt.Errorf("unexpected command after initialization: %s %v", tool, args)
		}
		initCalls++
		return gitclient.Execute(ctx, tool, dir, args...)
	}}}
	checkpointErr := errors.New("fixture: publication checkpoint could not be saved")
	save := func() error {
		if p.Stage == "commit" {
			return checkpointErr
		}
		saved = p
		// Simulate losing the result after durably recording the staging evidence.
		return checkpointErr
	}
	if err := s.applyPublish(ctx, root, "", &p, save); !errors.Is(err, checkpointErr) {
		t.Fatalf("expected interruption after recording staged initialization: %v", err)
	}
	if _, err := root.Lstat(filepath.FromSlash("example/.git")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the initialized directory was installed before the journal confirmed staging: %v", err)
	}
	p = saved
	if err := s.applyPublish(ctx, root, "", &p, save); !errors.Is(err, checkpointErr) {
		t.Fatalf("expected failed checkpoint after local initialization: %v", err)
	}
	gitID, err := fileops.ID(root, "example/.git")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.applyPublish(ctx, root, "", &legacy, save); err == nil {
		t.Fatal("adopted a Git directory without a recorded identity")
	} else {
		requireCode(t, err, "PLAN_STALE")
	}
	p = saved
	if err := s.applyPublish(ctx, root, "", &p, save); !errors.Is(err, checkpointErr) {
		t.Fatalf("publication did not resume from its recorded initialization: %v", err)
	}
	if p.GitIdentity != gitID || p.Stage != "commit" || initCalls != 1 {
		t.Fatalf("resume lost the installed Git directory: stage=%s, identity=%s, init calls=%d", p.Stage, p.GitIdentity, initCalls)
	}
}

func TestPublishPreservesCheckoutCreatedAfterStagingCheckpoint(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.Mkdir("example", 0700); err != nil {
		t.Fatal(err)
	}
	folderID, err := fileops.ID(root, "example")
	if err != nil {
		t.Fatal(err)
	}
	p := PublishProject{Path: "example", FolderIdentity: folderID, Stage: "initialize"}
	var saved PublishProject
	const gitPath = "example/.git"
	project := filepath.Join(root.Name(), "example")
	var otherID string
	s := &Store{}
	err = s.initializePublish(t.Context(), root, &p, func() error {
		if p.Stage != "initialize" || p.GitIdentity == "" || p.GitStage == "" {
			t.Fatalf("expected the staging checkpoint before placement: %+v", p)
		}
		saved = p
		gitFixture(t, project, "init", "--template=", "--initial-branch=external")
		var err error
		otherID, err = fileops.ID(root, gitPath)
		return err
	})
	requireCode(t, err, "PATH_CONFLICT")
	if id, err := fileops.ID(root, gitPath); err != nil || id != otherID {
		t.Fatalf("the concurrent checkout was replaced: identity=%s, error=%v", id, err)
	}
	if branch := gitFixture(t, project, "symbolic-ref", "HEAD"); branch != "refs/heads/external" {
		t.Fatalf("the concurrent checkout was modified: HEAD=%s", branch)
	}
	if id, err := fileops.ID(root, "example/"+saved.GitStage+"/.git"); err != nil || id != saved.GitIdentity {
		t.Fatalf("the blocked publication lost its staged Git directory: identity=%s, error=%v", id, err)
	}

	if err := root.Rename(filepath.FromSlash(gitPath), "external.git"); err != nil {
		t.Fatal(err)
	}
	p = saved
	if err := s.initializePublish(t.Context(), root, &p, func() error { return nil }); err != nil {
		t.Fatalf("could not resume the original publication: %v", err)
	}
	if id, err := fileops.ID(root, gitPath); err != nil || id != saved.GitIdentity || p.Stage != "commit" {
		t.Fatalf("the resumed publication lost its staged identity: stage=%s, identity=%s, error=%v", p.Stage, id, err)
	}
}

func TestPublishExistingFolderResumesAfterFailedPush(t *testing.T) {
	s, workspaceRoot, workspace := registeredFixture(t)
	ctx := context.Background()
	remote := filepath.Join(t.TempDir(), "empty.git")
	gitFixture(t, workspaceRoot, "init", "--bare", "--initial-branch=main", remote)
	project := filepath.Join(workspaceRoot, "Ideas", "example")
	if err := os.MkdirAll(project, 0700); err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{"README.md": "reviewed\n", "local.txt": "private draft\n", ".env": "private variable\n", ".gitignore": "ignored.txt\n", "ignored.txt": "ignored\n", ".warigari": "existing local file\n"} {
		if err := os.WriteFile(filepath.Join(project, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	creates, pushes := 0, 0
	s.Git = &gitclient.Client{Run: func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
		if tool == "gh" {
			if args[0] == "auth" {
				return []byte(`{"hosts":{"github.com":[{"login":"developer","active":true,"state":"success"}]}}`), nil
			}
			if !slices.Contains(args, "private=true") {
				t.Fatalf("missing private creation: %v", args)
			}
			creates++
			return []byte(`{"full_name":"developer/example","private":true}`), nil
		}
		args = slices.Clone(args)
		if slices.Contains(args, "commit-tree") || slices.Contains(args, "GIT_AUTHOR_IDENT") {
			args = append([]string{"-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid"}, args...)
		}
		if slices.Contains(args, "push") || slices.Contains(args, "fetch") {
			if slices.Contains(args, "push") {
				pushes++
				if pushes == 1 {
					return nil, domain.Fail("NETWORK_FAILED", "Disposable transport failed.")
				}
			}
			args[slices.Index(args, "origin")] = remote
		}
		return gitclient.Execute(ctx, tool, dir, args...)
	}}
	if _, err := s.GitHub(ctx, "auth.select", map[string]any{"account": "developer"}, true); err != nil {
		t.Fatal(err)
	}
	const relative = "Ideas/example"
	review, err := s.Publish(ctx, workspace, relative, "", "example", nil, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(project, ".git")); !errors.Is(err, os.ErrNotExist) || creates != 0 {
		t.Fatalf("preview mutated the folder or remote: %v, %d", err, creates)
	}
	for _, file := range review.Files {
		if file.Path == ".env" || file.Path == "ignored.txt" || file.Path == ".warigari" {
			t.Fatalf("preview contained excluded file %s", file.Path)
		}
	}
	selected := []string{"README.md"}
	source := filepath.Join(project, "README.md")
	if err := os.WriteFile(source, []byte("changed since review\n"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = s.Publish(ctx, workspace, relative, "developer", "example", selected, review.review(), true)
	requireCode(t, err, "PLAN_STALE")
	if _, err := os.Stat(filepath.Join(project, ".git")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a stale review initialized the checkout: %v", err)
	}
	if err := os.WriteFile(source, []byte("reviewed\n"), 0600); err != nil {
		t.Fatal(err)
	}
	first, err := s.Publish(ctx, workspace, relative, "developer", "example", selected, review.review(), true)
	if err == nil || first.Stage != "push" || creates != 1 {
		t.Fatalf("expected retryable failure after private creation: %s, %d, %v", first.Stage, creates, err)
	}
	resume, err := s.Publish(ctx, workspace, relative, "", "example", nil, "", false)
	if err != nil || !slices.Equal(resume.Selected, selected) {
		t.Fatalf("resume review is unavailable: %+v, %v", resume, err)
	}
	result, err := s.Publish(ctx, workspace, relative, "developer", "example", resume.Selected, resume.review(), true)
	if err != nil || result.Stage != "done" || creates != 1 || pushes != 2 {
		t.Fatalf("publication did not resume once: %+v, %d, %d, %v", result, creates, pushes, err)
	}
	if files := gitFixture(t, remote, "ls-tree", "--name-only", "-r", "main"); files != "README.md" {
		t.Fatalf("unexpected remote contents: %q", files)
	}
	if upstream := gitFixture(t, project, "rev-parse", "--abbrev-ref", "@{upstream}"); upstream != "origin/main" {
		t.Fatalf("unexpected upstream: %q", upstream)
	}
	if body, err := os.ReadFile(filepath.Join(project, "local.txt")); err != nil || string(body) != "private draft\n" {
		t.Fatalf("unselected file changed: %q, %v", body, err)
	}
	view, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	w, l := view.Snapshot.Find(workspace)
	repo := editRepo(w, result.RepositoryID)
	b := binding(l, result.RepositoryID)
	if repo == nil || repo.GitHub == nil || !strings.EqualFold(repo.GitHub.Name, "example") || b == nil || b.ActualPath != relative || b.DirectoryIdentity == nil {
		t.Fatalf("expected verified catalog binding: %+v, %+v", repo, b)
	}
	if _, err := s.Publish(ctx, workspace, relative, "developer", "example", selected, review.review(), true); err != nil || creates != 1 || pushes != 2 {
		t.Fatalf("completed execution was replayed: %d, %d, %v", creates, pushes, err)
	}
}
