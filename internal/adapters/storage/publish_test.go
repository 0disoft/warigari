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

func TestPublishReviewExcludesUnselectablePaths(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.Mkdir("project", 0700); err != nil {
		t.Fatal(err)
	}
	const invalid = "note\x7f.txt"
	for _, name := range []string{"note.txt", invalid} {
		if err := root.WriteFile("project/"+name, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	candidates, err := (&Store{}).publishCandidates(t.Context(), root.Name(), "project")
	if err != nil || !slices.Contains(candidates, invalid) {
		t.Fatalf("Git candidates %q: %v", candidates, err)
	}
	files, err := publishFiles(t.Context(), root, "project", candidates)
	if err != nil {
		t.Fatal(err)
	}
	validator, err := domain.DefaultValidator()
	if err != nil {
		t.Fatal(err)
	}
	for _, file := range files {
		request := map[string]any{
			"apiVersion": 1, "requestId": domain.ID("req"), "workspaceId": domain.ID("ws"), "mode": "execute", "command": "repo.publish",
			"arguments": map[string]any{"name": "project", "relativePath": "project", "skipMetadata": true, "review": domain.Hash(files), "files": []string{file.Path}},
		}
		if err := validator.CheckTyped("request", request, nil); err != nil {
			t.Errorf("review offered invalid path %q: %v", file.Path, err)
		}
	}
	if len(files) != 1 || files[0].Path != "note.txt" {
		t.Fatalf("unexpected review: %+v", files)
	}
}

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

func TestPublishPreservesGitProbeFailures(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	if err := root.Mkdir("project", 0700); err != nil {
		t.Fatal(err)
	}
	identity, err := fileops.ID(root, "project")
	if err != nil {
		t.Fatal(err)
	}
	for _, probe := range []string{"symbolic-ref", "GIT_AUTHOR_IDENT", "get-url", "rev-parse"} {
		t.Run(probe, func(t *testing.T) {
			stage := "commit"
			if probe == "get-url" || probe == "rev-parse" {
				stage = "push"
			}
			p := PublishProject{Path: "project", FolderIdentity: identity, Stage: stage, Account: "developer", Owner: "developer", Name: "example"}
			stopped := domain.Fail("CANCELLED", "Git probe timed out.")
			s := Store{Git: &gitclient.Client{Run: func(_ context.Context, tool, dir string, args ...string) ([]byte, error) {
				switch {
				case tool == "gh" && args[0] == "auth":
					return []byte(`{"hosts":{"github.com":[{"login":"developer","active":true,"state":"success"}]}}`), nil
				case slices.Contains(args, probe):
					return nil, stopped
				case slices.Contains(args, "symbolic-ref"):
					return []byte("refs/heads/main"), nil
				case slices.Contains(args, "for-each-ref"), slices.Contains(args, "ls-files"):
					return nil, nil
				case slices.Contains(args, "get-url"):
					return []byte("https://github.com/developer/example.git"), nil
				case args[len(args)-1] == "remote":
					return []byte("origin"), nil
				default:
					t.Fatalf("unexpected command: %s %v", tool, args)
					return nil, nil
				}
			}}}
			err := s.applyPublish(t.Context(), root, "", &p, func() error { t.Fatal("unexpected checkpoint"); return nil })
			if !errors.Is(err, stopped) || p.Stage != stage {
				t.Fatalf("expected original failure in %s, got %v in %s", stage, err, p.Stage)
			}
		})
	}
}

func TestPublishExistingFolderResumesAfterPartialFailure(t *testing.T) {
	t.Run("required metadata", func(t *testing.T) { testPublishExistingFolder(t, false) })
	t.Run("explicit skip", func(t *testing.T) { testPublishExistingFolder(t, true) })
}

func testPublishExistingFolder(t *testing.T, skip bool) {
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
	creates, edits, pushes := 0, 0, 0
	s.Git = &gitclient.Client{Run: func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
		if tool == "gh" {
			if args[0] == "auth" {
				return []byte(`{"hosts":{"github.com":[{"login":"developer","active":true,"state":"success"}]}}`), nil
			}
			if args[0] == "repo" {
				if args[1] == "view" && args[2] == "developer/example" {
					return []byte(`{"nameWithOwner":"developer/example","isPrivate":true,"viewerPermission":"ADMIN"}`), nil
				}
				expected := []string{"repo", "edit", "github.com/developer/example", "--description=Example repository",
					"--homepage=https://example.org/project", "--add-topic=cli,developer-tools"}
				if skip || !slices.Equal(args, expected) {
					t.Fatalf("unexpected metadata edit: %v", args)
				}
				edits++
				if edits == 1 {
					return nil, domain.Fail("NETWORK_FAILED", "Disposable metadata update failed.")
				}
				return nil, nil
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
				if !skip && edits != 2 {
					t.Fatal("push started before the reviewed metadata was applied")
				}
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
	request := PublishRequest{PublishDestination: PublishDestination{RelativePath: relative, Name: "example"}}
	_, err := s.Publish(ctx, workspace, request, false)
	requireCode(t, err, "INVALID_ARGUMENT")
	request.PublicationMetadata = domain.PublicationMetadata{SkipMetadata: true}
	if !skip {
		request.PublicationMetadata = domain.PublicationMetadata{
			Description: "Example repository", Homepage: "https://example.org/project", Topics: []string{"developer-tools", "cli"},
		}
	}
	review, err := s.Publish(ctx, workspace, request, false)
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
	request.Files, request.Review = selected, review.review()
	unreviewed := request
	unreviewed.Files = []string{"README.md", ".env"}
	_, err = s.Publish(ctx, workspace, unreviewed, true)
	requireCode(t, err, "INVALID_ARGUMENT")
	if _, err := os.Stat(filepath.Join(project, ".git")); !errors.Is(err, os.ErrNotExist) || creates != 0 || edits != 0 || pushes != 0 {
		t.Fatalf("unreviewed selection started publication: %v, creates=%d edits=%d pushes=%d", err, creates, edits, pushes)
	}
	if !skip {
		changed := request
		changed.Description = "A different description"
		_, err := s.Publish(ctx, workspace, changed, true)
		requireCode(t, err, "PLAN_STALE")
		if _, err := os.Stat(filepath.Join(project, ".git")); !errors.Is(err, os.ErrNotExist) || creates != 0 || edits != 0 {
			t.Fatalf("publishing changed metadata bypassed the preview: %v, creates %d, edits %d", err, creates, edits)
		}
	}
	source := filepath.Join(project, "README.md")
	if err := os.WriteFile(source, []byte("changed since review\n"), 0600); err != nil {
		t.Fatal(err)
	}
	_, err = s.Publish(ctx, workspace, request, true)
	requireCode(t, err, "PLAN_STALE")
	if _, err := os.Stat(filepath.Join(project, ".git")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a stale review initialized the checkout: %v", err)
	}
	if err := os.WriteFile(source, []byte("reviewed\n"), 0600); err != nil {
		t.Fatal(err)
	}
	first, err := s.Publish(ctx, workspace, request, true)
	if !skip {
		if err == nil || first.Result()["stage"] != "metadata" || creates != 1 || pushes != 0 {
			t.Fatalf("expected a resumable metadata failure: %v, %d, %d, %v", first.Result()["stage"], creates, pushes, err)
		}
		changed := request
		changed.PublicationMetadata = domain.PublicationMetadata{SkipMetadata: true}
		saved, previewErr := s.Publish(ctx, workspace, changed, false)
		if previewErr != nil || saved.Metadata == nil || !saved.Metadata.Equal(*review.Metadata) || saved.review() != review.review() {
			t.Fatalf("review did not return saved metadata: %+v, %v", saved.Metadata, previewErr)
		}
		_, err = s.Publish(ctx, workspace, changed, true)
		requireCode(t, err, "PLAN_STALE")

		// Simulate an older journal that lost its creation checkpoint but has the creation receipt.
		legacy := first
		legacy.Version, legacy.Stage, legacy.Metadata = 1, "create", nil
		key := strings.TrimPrefix(domain.Hash([]string{workspace, domain.Fold(relative)}), "sha256:")
		err = s.locked(ctx, true, func(data *os.Root) error {
			raw, err := domain.Encode(legacy)
			if err != nil {
				return err
			}
			return atomic(data, "publish-projects/"+key+".json", raw)
		})
		if err != nil {
			t.Fatal(err)
		}
		migration, migrationErr := s.Publish(ctx, workspace, request, false)
		if migrationErr != nil || migration.Version != 2 || migration.review() != request.Review {
			t.Fatalf("legacy publication could not review its metadata: %+v, %v", migration, migrationErr)
		}
		first, err = s.Publish(ctx, workspace, request, true)
	}
	requireCode(t, err, "NETWORK_FAILED")
	if first.Stage != "push" || creates != 1 || pushes != 1 {
		t.Fatalf("expected retryable failure on the first push: %s, %d creates, %d pushes", first.Stage, creates, pushes)
	}
	resume, err := s.Publish(ctx, workspace, request, false)
	if err != nil || !slices.Equal(resume.Selected, selected) {
		t.Fatalf("resume review is unavailable: %+v, %v", resume, err)
	}
	request.Files, request.Review = resume.Selected, resume.review()
	result, err := s.Publish(ctx, workspace, request, true)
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
	if _, err := s.Publish(ctx, workspace, request, true); err != nil || creates != 1 || pushes != 2 {
		t.Fatalf("completed execution was replayed: %d, %d, %v", creates, pushes, err)
	}
	if skip && edits != 0 || !skip && edits != 2 {
		t.Fatalf("unexpected number of metadata edit attempts: %d", edits)
	}
}

func TestPublishRejectsIndexChangesBeforeWritingTree(t *testing.T) {
	for _, tc := range []struct{ name, target string }{
		{"replace selected blob", "reviewed.txt"},
		{"add unselected file", "other.txt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			base := t.TempDir()
			project := filepath.Join(base, "project")
			gitFixture(t, base, "init", "--template=", "--initial-branch=main", "project")
			gitFixture(t, project, "config", "user.name", "Fixture")
			gitFixture(t, project, "config", "user.email", "fixture@example.invalid")
			for name, body := range map[string]string{"reviewed.txt": "approved", "other.txt": "not approved"} {
				if err := os.WriteFile(filepath.Join(project, name), []byte(body), 0600); err != nil {
					t.Fatal(err)
				}
			}
			root, err := os.OpenRoot(base)
			if err != nil {
				t.Fatal(err)
			}
			defer root.Close()
			files, err := publishFiles(t.Context(), root, "project", []string{"reviewed.txt", "other.txt"})
			if err != nil || len(files) != 2 {
				t.Fatalf("review: %+v, %v", files, err)
			}
			p := PublishProject{Path: "project", Files: files, Selected: []string{"reviewed.txt"}}
			other := gitFixture(t, project, "hash-object", "-w", "--no-filters", "other.txt")
			client := gitclient.New()
			changed := false
			git := func(args ...string) ([]byte, error) {
				switch args[0] {
				case "write-tree":
					if got := gitFixture(t, project, "show", ":reviewed.txt"); got != "approved" {
						t.Fatalf("unexpected initial blob %q", got)
					}
					gitFixture(t, project, "update-index", "--add", "--cacheinfo", "100644", other, tc.target)
					changed = true
				case "commit-tree", "update-ref":
					t.Fatalf("attempted %s after index change", args[0])
				}
				return client.Git(t.Context(), project, args...)
			}
			err = publishCommit(root, &p, git, func() error { t.Fatal("saved an unreviewed commit"); return nil })
			requireCode(t, err, "PLAN_STALE")
			if !changed || p.Commit != "" || gitFixture(t, project, "for-each-ref", "refs/heads") != "" {
				t.Fatalf("expected rejection after index change, changed=%v commit=%q", changed, p.Commit)
			}
			if got := gitFixture(t, project, "rev-parse", ":"+tc.target); got != other {
				t.Fatalf("index change overwritten: %s", got)
			}
		})
	}
}

func TestPublishSelectionLimits(t *testing.T) {
	var files []PublishFile
	var small, large []string
	for i := range 129 {
		name := fmt.Sprintf("small-%d.txt", i)
		small = append(small, name)
		files = append(files, PublishFile{Path: name, Size: 1})
	}
	for i := range 4 {
		name := fmt.Sprintf("large-%d.bin", i)
		large = append(large, name)
		files = append(files, PublishFile{Path: name, Size: 16 << 20})
	}
	for _, tc := range []struct {
		name     string
		selected []string
		valid    bool
	}{
		{"empty", nil, false},
		{"one file", small[:1], true},
		{"128 files", small[:128], true},
		{"129 files", small, false},
		{"64 MiB", large, true},
		{"64 MiB plus one byte", slices.Concat(large, small[:1]), false},
		{"nonadjacent duplicate", []string{small[0], small[1], small[0]}, false},
		{"unreviewed path", []string{small[0], "other.txt"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := validatePublishSelection(files, tc.selected)
			if !tc.valid {
				requireCode(t, err, "INVALID_ARGUMENT")
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}
