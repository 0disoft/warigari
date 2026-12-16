package storage

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"github.com/gofrs/flock"

	"warigari/internal/adapters/fileops"
	"warigari/internal/adapters/gitclient"
	"warigari/internal/domain"
)

type PublishFile struct {
	Path       string `json:"path"`
	Digest     string `json:"digest"`
	Size       int    `json:"size"`
	Executable bool   `json:"executable"`
}

type PublishReviewCounts struct {
	Candidates int `json:"candidates"`
	Excluded   int `json:"excluded"`
}

type PublishDestination struct {
	RelativePath string `json:"relativePath"`
	Owner        string `json:"owner"`
	Name         string `json:"name"`
	domain.PublicationMetadata
}

type PublishRequest struct {
	PublishDestination
	Files  []string `json:"files"`
	Review string   `json:"review"`
}

type PublishProject struct {
	ReviewCounts   *PublishReviewCounts        `json:"-"`
	Version        int                         `json:"schemaVersion"`
	Path           string                      `json:"path"`
	Owner          string                      `json:"owner"`
	Name           string                      `json:"name"`
	Account        string                      `json:"account"`
	Metadata       *domain.PublicationMetadata `json:"metadata,omitempty"`
	MetadataReady  bool                        `json:"metadataReady,omitempty"`
	Files          []PublishFile               `json:"files"`
	FolderIdentity string                      `json:"folderIdentity"`
	RootEvidence   string                      `json:"rootEvidence"`
	Selected       []string                    `json:"selected,omitempty"`
	Stage          string                      `json:"stage"`
	RequestID      string                      `json:"requestId,omitempty"`
	GitStage       string                      `json:"gitStage,omitempty"`
	GitIdentity    string                      `json:"gitIdentity,omitempty"`
	Commit         string                      `json:"commit,omitempty"`
	RepositoryID   string                      `json:"repositoryId,omitempty"`
}

func (s *Store) publishWorkspace(ctx context.Context, workspace string) (View, string, string, error) {
	var view View
	err := s.locked(ctx, false, func(data *os.Root) error {
		var err error
		view, err = s.load(data, true)
		if err != nil {
			return err
		}
		return s.guardOperations(data, workspace)
	})
	if err != nil {
		return view, "", "", err
	}
	_, local := view.Snapshot.Find(workspace)
	if local == nil {
		return view, "", "", domain.Fail("RESOURCE_NOT_FOUND", "Attach a workspace root before publishing a folder.")
	}
	root, evidence, err := VerifyRoot(local.Root, s.Directory, nil)
	return view, root, evidence, err
}

func (s *Store) Publish(ctx context.Context, workspace string, request PublishRequest, execute bool) (PublishProject, error) {
	var p PublishProject
	metadata, err := request.PublicationMetadata.Normalize()
	if err != nil {
		return p, err
	}
	relative, owner, name := request.RelativePath, request.Owner, request.Name
	selected, review := request.Files, request.Review
	if err := fileops.Relative(relative, false); err != nil {
		return p, err
	}
	view, rootPath, evidence, err := s.publishWorkspace(ctx, workspace)
	if err != nil {
		return p, err
	}
	if err := requireApprovedJob(ctx, execute && view.Snapshot.Catalog.Version == 2); err != nil {
		return p, err
	}
	root, err := os.OpenRoot(rootPath)
	if err != nil {
		return p, err
	}
	defer root.Close()
	identity, err := fileops.ID(root, relative)
	if err != nil {
		return p, domain.Fail("PATH_INVALID", "Choose an existing folder inside the workspace without linked ancestors.")
	}
	account, err := s.selectedGitHub(ctx)
	if err != nil {
		return p, err
	}
	if account == "" {
		return p, domain.Fail("USER_SELECTION_REQUIRED", "Select a GitHub account before publishing a project.")
	}
	if owner == "" {
		owner = account
	}
	if !gitclient.LoginName.MatchString(owner) || !gitclient.RepoName.MatchString(name) || name == "." || name == ".." {
		return p, domain.Fail("INVALID_ARGUMENT", "Enter a valid GitHub owner and repository name and select a GitHub account.")
	}
	key := strings.TrimPrefix(domain.Hash([]string{workspace, domain.Fold(relative)}), "sha256:")
	journal := "publish-projects/" + key + ".json"
	readProject := func(data *os.Root) error {
		raw, err := read(data, journal)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if _, err := domain.Parse(raw); err != nil || json.Unmarshal(raw, &p) != nil {
			return domain.Fail("SCHEMA_INVALID", "The saved publication cannot be read.")
		}
		if (p.Version != 1 && p.Version != 2) || p.Stage == "" || validatePublishSelection(p.Files, p.Selected) != nil ||
			(p.Version == 2 && p.Metadata == nil) || (p.Version == 1 && (p.Metadata != nil || p.MetadataReady)) {
			return domain.Fail("SCHEMA_INVALID", "The saved publication is invalid or uses an unsupported version.")
		}
		if p.Metadata != nil {
			normalized, err := p.Metadata.Normalize()
			if err != nil || !p.Metadata.Equal(normalized) {
				return domain.Fail("SCHEMA_INVALID", "The saved publication metadata is invalid.")
			}
		}
		return nil
	}
	if execute {
		if err := s.locked(ctx, true, func(data *os.Root) error { return directory(data, "publish-projects") }); err != nil {
			return p, err
		}
		lock := flock.New(filepath.Join(s.Directory, "publish-projects", strings.TrimPrefix(domain.Hash(identity), "sha256:")+".lock"), flock.SetPermissions(0600))
		defer lock.Close()
		wait, cancel := context.WithTimeout(ctx, 2*time.Second)
		ok, err := lock.TryLockContext(wait, 20*time.Millisecond)
		cancel()
		if err != nil || !ok {
			return p, domain.Fail("PLAN_BLOCKED", "This folder is already being published. Try again when it finishes.")
		}
	}
	if err := s.locked(ctx, false, readProject); err != nil {
		return p, err
	}
	if p.Stage != "" {
		if p.Path != relative || !strings.EqualFold(p.Owner, owner) || !strings.EqualFold(p.Name, name) || p.Account != account {
			return p, domain.Fail("PLAN_BLOCKED", "This folder has a publication for a different repository or account. Review the original destination.")
		}
		if p.FolderIdentity != identity || p.RootEvidence != evidence {
			return p, domain.Fail("PLAN_STALE", "The original workspace or project folder changed.")
		}
		if p.Stage == "done" {
			return p, nil
		}
		if p.Version == 1 {
			p.Version, p.Metadata = 2, &metadata
		} else if execute && !p.Metadata.Equal(metadata) {
			return p, domain.Fail("PLAN_STALE", "Resume with the previously reviewed GitHub metadata.")
		}
		if !execute {
			return p, nil
		}
		if review != p.review() || domain.Hash(p.Selected) != domain.Hash(selected) {
			return p, domain.Fail("PLAN_STALE", "Resume with the previously reviewed file selection.")
		}
	} else {
		if _, err := root.Lstat(".git"); !errors.Is(err, os.ErrNotExist) {
			return p, domain.Fail("GIT_STRUCTURE_UNSUPPORTED", "Choose a workspace whose root is outside the project Git repository.")
		}
		if _, err := root.Lstat(filepath.FromSlash(relative + "/.git")); !errors.Is(err, os.ErrNotExist) {
			return p, domain.Fail("GIT_STRUCTURE_UNSUPPORTED", "Select a project folder that has not been initialized as a Git repository.")
		}
		p = PublishProject{Version: 2, Path: relative, Owner: owner, Name: name, Account: account, Metadata: &metadata, FolderIdentity: identity, RootEvidence: evidence, RepositoryID: domain.ID("repo")}
		if _, err := s.publishPlacement(ctx, root, view.Snapshot, workspace, p); err != nil {
			return p, err
		}
		if _, err := s.gitClient().Active(ctx, account); err != nil {
			return p, err
		}
		eligible, err := s.publishCandidates(ctx, rootPath, relative)
		if err != nil {
			return p, err
		}
		p.Files, err = publishFiles(ctx, root, relative, eligible)
		if err != nil {
			return p, err
		}
		p.ReviewCounts = &PublishReviewCounts{Candidates: len(eligible), Excluded: len(eligible) - len(p.Files)}
		if !execute {
			return p, nil
		}
		if p.review() != review {
			return p, domain.Fail("PLAN_STALE", "The folder or its files changed. Review them again.")
		}
		if err := validatePublishSelection(p.Files, selected); err != nil {
			return p, err
		}
		p.Selected = selected
		p.RequestID = domain.ID("req")
		p.Stage = "initialize"
	}
	save := func() error {
		return s.locked(ctx, true, func(data *os.Root) error {
			raw, err := domain.Encode(p)
			if err != nil {
				return err
			}
			return atomic(data, journal, raw)
		})
	}
	if err := save(); err != nil {
		return p, err
	}
	err = s.applyPublish(ctx, root, workspace, &p, save)
	return p, err
}

func (p PublishProject) reviewInputs() []any {
	return []any{p.Path, p.Owner, p.Name, p.Account, p.FolderIdentity, p.RootEvidence, p.Files}
}

func (p PublishProject) review() string {
	inputs := p.reviewInputs()
	if p.Metadata != nil {
		inputs = append(inputs, p.Metadata)
	}
	return domain.Hash(inputs)
}

func (p PublishProject) pendingMetadata() bool {
	return (p.Stage == "push" || p.Stage == "register") && p.Metadata != nil && !p.Metadata.SkipMetadata && !p.MetadataReady
}

func (p PublishProject) Result() map[string]any {
	stage := p.Stage
	if p.pendingMetadata() {
		stage = "metadata"
	}
	result := map[string]any{"path": p.Path, "owner": p.Owner, "name": p.Name, "files": p.Files, "selected": p.Selected,
		"stage": stage, "commit": p.Commit, "repositoryId": p.RepositoryID, "review": p.review()}
	if p.Metadata != nil {
		result["metadata"] = p.Metadata
	}
	return result
}

func validatePublishSelection(files []PublishFile, names []string) error {
	available := make(map[string]int, len(files))
	for _, f := range files {
		available[f.Path] = f.Size
	}
	if len(names) == 0 || len(names) > 128 {
		return domain.Fail("INVALID_ARGUMENT", "Select between 1 and 128 reviewed files.")
	}
	total := 0
	for _, name := range names {
		size, ok := available[name]
		if !ok {
			return domain.Fail("INVALID_ARGUMENT", "Select only files in the review, once each.")
		}
		delete(available, name)
		total += size
	}
	if total > 64<<20 {
		return domain.Fail("INVALID_ARGUMENT", "Select at most 64 MiB for the first commit.")
	}
	return nil
}

func (s *Store) applyPublish(ctx context.Context, root *os.Root, workspace string, p *PublishProject, save func() error) error {
	client := s.gitClient()
	dir := filepath.Join(root.Name(), filepath.FromSlash(p.Path))
	git := func(args ...string) ([]byte, error) {
		actual, err := fileops.ID(root, p.Path)
		if err != nil || actual != p.FolderIdentity {
			return nil, domain.Fail("PLAN_STALE", "The selected folder was replaced.")
		}
		if p.GitIdentity != "" {
			actual, err = fileops.ID(root, p.Path+"/.git")
			if err != nil || actual != p.GitIdentity {
				return nil, domain.Fail("PLAN_STALE", "The initialized Git directory was replaced.")
			}
		}
		return client.Git(ctx, dir, args...)
	}
	if _, err := client.Active(ctx, p.Account); err != nil {
		return err
	}
	if p.Stage == "initialize" {
		if err := s.initializePublish(ctx, root, p, save); err != nil {
			return err
		}
	}
	if p.Stage == "commit" {
		if err := publishCommit(root, p, git, save); err != nil {
			return err
		}
		p.Stage = "create"
		if err := save(); err != nil {
			return err
		}
	}
	url := "https://github.com/" + p.Owner + "/" + p.Name + ".git"
	if p.Stage == "create" {
		// Keep the creation digest compatible with receipts written before metadata was added.
		if _, err := s.createGitHub(ctx, p.Owner, p.Name, p.Account, p.RequestID, domain.Hash(p.reviewInputs())); err != nil {
			return err
		}
		p.Stage = "push"
		if err := save(); err != nil {
			return err
		}
	}
	if p.pendingMetadata() {
		repository := domain.GitHub{Host: "github.com", Owner: p.Owner, Name: p.Name}
		if err := client.ApplyPublicationMetadata(ctx, repository, *p.Metadata); err != nil {
			return err
		}
		p.MetadataReady = true
		if err := save(); err != nil {
			return err
		}
	}
	if p.Stage == "push" {
		remotes, err := git("remote")
		if err != nil {
			return err
		}
		if len(remotes) == 0 {
			if _, err := git("remote", "add", "origin", url); err != nil {
				return err
			}
		}
		for _, flags := range [][]string{{"--all"}, {"--push", "--all"}} {
			origin, err := git(append(append([]string{"remote", "get-url"}, flags...), "origin")...)
			if err != nil || string(origin) != url {
				return publishProbeError(err, "PLAN_STALE", "The origin destination changed. Inspect the local Git configuration.")
			}
		}
		head, err := git("rev-parse", "refs/heads/main")
		if err != nil || string(head) != p.Commit {
			return publishProbeError(err, "PLAN_STALE", "The local main branch changed after review.")
		}
		if _, err := git("-c", "credential.helper=", "-c", "credential.https://github.com.helper=!gh auth git-credential", "push", "--no-follow-tags", "--recurse-submodules=no", "origin", p.Commit+":refs/heads/main"); err != nil {
			return err
		}
		if _, err := git("-c", "credential.helper=", "-c", "credential.https://github.com.helper=!gh auth git-credential", "fetch", "--no-tags", "--", "origin", "refs/heads/main:refs/remotes/origin/main"); err != nil {
			return err
		}
		if _, err := git("branch", "--set-upstream-to=origin/main", "main"); err != nil {
			return err
		}
		p.Stage = "register"
		if err := save(); err != nil {
			return err
		}
	}
	if p.Stage != "register" {
		return domain.Fail("SCHEMA_INVALID", "The saved publication stage is unavailable.")
	}
	if err := s.finishPublish(ctx, root, workspace, *p); err != nil {
		return err
	}
	p.Stage = "done"
	return save()
}

func (s *Store) initializePublish(ctx context.Context, root *os.Root, p *PublishProject, save func() error) error {
	project, err := root.OpenRoot(filepath.FromSlash(p.Path))
	if err != nil {
		return err
	}
	defer project.Close()
	if actual, err := fileops.ID(project, "."); err != nil || actual != p.FolderIdentity {
		return domain.Fail("PLAN_STALE", "The selected folder was replaced.")
	}

	const stagePrefix = ".warigari-init-"
	_, destinationErr := project.Lstat(".git")
	if p.GitIdentity == "" {
		if !errors.Is(destinationErr, os.ErrNotExist) {
			return domain.Fail("PLAN_STALE", "A Git directory appeared before initialization was confirmed. Inspect the folder before continuing.")
		}
		// Stage on the project volume so the final placement is one native rename.
		p.GitStage = stagePrefix + strings.TrimPrefix(domain.ID("stage"), "stage_")
		if err := project.Mkdir(p.GitStage, 0700); err != nil {
			return err
		}
		if _, err := s.gitClient().Git(ctx, filepath.Join(project.Name(), p.GitStage), "init", "--template=", "--object-format=sha1", "--initial-branch=main"); err != nil {
			return err
		}
		p.GitIdentity, err = fileops.ID(project, p.GitStage+"/.git")
		if err != nil {
			return err
		}
		// Persist ownership before exposing the Git directory at the project path.
		if err := save(); err != nil {
			return err
		}
	}

	if errors.Is(destinationErr, os.ErrNotExist) {
		stage := p.GitStage
		if path.Base(stage) != stage || !strings.HasPrefix(stage, stagePrefix) || fileops.Relative(stage, false) != nil {
			return domain.Fail("SCHEMA_INVALID", "The saved Git initialization stage is invalid.")
		}
		if _, err := fileops.ID(project, stage); err != nil {
			return domain.Fail("PLAN_STALE", "The saved Git initialization stage is unavailable.")
		}
		staged, err := project.OpenRoot(stage)
		if err != nil {
			return err
		}
		err = fileops.InstallGitDirectory(staged, project, p.GitIdentity)
		staged.Close()
		if err != nil {
			return err
		}
		_ = project.Remove(stage)
	}
	if actual, err := fileops.ID(project, ".git"); err != nil || actual != p.GitIdentity {
		return domain.Fail("PLAN_STALE", "The initialized Git directory was replaced.")
	}
	p.GitStage = ""
	p.Stage = "commit"
	return save()
}
