package storage

import (
	"context"
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"warigari/internal/adapters/discovery"
	"warigari/internal/adapters/fileops"
	"warigari/internal/domain"
)

const maxPublishFile = 16 << 20

// A disposable Git directory applies the project's ignore rules during review.
func (s *Store) publishCandidates(ctx context.Context, root, folder string) ([]string, error) {
	tmp, err := os.MkdirTemp("", "warigari-publish-preview-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	client := s.gitClient()
	if _, err := client.Git(ctx, tmp, "init", "--bare", "--template="); err != nil {
		return nil, err
	}
	project := filepath.Join(root, filepath.FromSlash(folder))
	raw, err := client.Git(ctx, project, "--git-dir="+tmp, "--work-tree="+project, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil, err
	}
	if len(raw) == 0 {
		return nil, nil
	}
	return strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00"), nil
}

func publishFiles(ctx context.Context, root *os.Root, folder string, candidates []string) ([]PublishFile, error) {
	files := []PublishFile{}
	if len(candidates) > 20000 {
		return nil, domain.Fail("PRECONDITION_FAILED", "Too many paths are eligible under Git ignore rules. Narrow the project or update its ignore rules.")
	}
	// Keep the old directory-by-directory order so reviewed hashes stay valid.
	slices.SortFunc(candidates, func(a, b string) int {
		return slices.Compare(strings.Split(a, "/"), strings.Split(b, "/"))
	})
	checked := map[string]bool{}
	var total int64
	for _, candidate := range candidates {
		if ctx.Err() != nil {
			return nil, domain.Fail("CANCELLED", "File review was cancelled.")
		}
		isDirectory := strings.HasSuffix(candidate, "/")
		relative := strings.TrimSuffix(candidate, "/")
		parts := strings.Split(relative, "/")
		base := strings.ToLower(parts[len(parts)-1])
		directories := parts[:len(parts)-1]
		if isDirectory {
			directories = parts
		}
		if slices.ContainsFunc(directories, func(name string) bool {
			return !strings.EqualFold(name, ".git") && slices.Contains(discovery.DefaultExclusions, strings.ToLower(name))
		}) {
			continue
		}
		if slices.ContainsFunc(parts, func(name string) bool { return strings.EqualFold(name, ".git") }) {
			return nil, nestedPublishRepository()
		}
		// The publication request rejects ASCII control characters in selected paths.
		if fileops.Relative(relative, false) != nil || strings.IndexFunc(relative, func(r rune) bool {
			return r < 0x20 || r == 0x7f
		}) >= 0 {
			continue
		}
		if !isDirectory && (base == ".warigari" || base == ".env" || strings.HasPrefix(base, ".env.") ||
			strings.HasSuffix(base, ".pem") || strings.HasSuffix(base, ".key")) {
			continue
		}
		parent := folder
		for _, component := range directories {
			parent = path.Join(parent, component)
			if checked[parent] {
				continue
			}
			if err := discovery.NoLinks(root, parent, true); err != nil {
				return nil, err
			}
			if _, err := root.Lstat(filepath.FromSlash(path.Join(parent, ".git"))); err == nil {
				return nil, nestedPublishRepository()
			} else if !errors.Is(err, os.ErrNotExist) {
				return nil, err
			}
			checked[parent] = true
		}
		if isDirectory {
			continue
		}
		name := path.Join(folder, relative)
		info, err := root.Lstat(filepath.FromSlash(name))
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() || info.Size() > maxPublishFile {
			continue
		}
		if len(files) >= 1024 || total+info.Size() > 128<<20 {
			return nil, domain.Fail("PRECONDITION_FAILED", "The folder exceeds the file review limit for a first publication.")
		}
		data, err := discovery.ReadFile(root, name, maxPublishFile)
		if err != nil {
			return nil, err
		}
		total += int64(len(data))
		if total > 128<<20 {
			return nil, domain.Fail("PRECONDITION_FAILED", "The folder exceeds the file review limit for a first publication.")
		}
		files = append(files, PublishFile{Path: relative, Digest: domain.Digest(data), Size: len(data), Executable: info.Mode().Perm()&0100 != 0})
	}
	return files, nil
}

func nestedPublishRepository() error {
	return domain.Fail("GIT_STRUCTURE_UNSUPPORTED", "A nested Git repository cannot be included in a new project.")
}

// Keep specific failures such as cancellation when a Git probe could not run.
func publishProbeError(err error, code, message string) error {
	if err != nil && gitProblemCode(err) != "GIT_FAILED" {
		return err
	}
	return domain.Fail(code, message)
}

func publishCommit(root *os.Root, p *PublishProject, git func(...string) ([]byte, error), save func() error) error {
	head, err := git("symbolic-ref", "HEAD")
	if err != nil || string(head) != "refs/heads/main" {
		return publishProbeError(err, "PLAN_STALE", "The new checkout is no longer on main.")
	}
	tip, err := git("for-each-ref", "--format=%(objectname)", "refs/heads/main")
	if err != nil {
		return err
	}
	if len(tip) != 0 {
		if p.Commit != "" && string(tip) == p.Commit {
			return nil
		}
		return domain.Fail("PLAN_STALE", "The local branch already has a different commit.")
	}
	if p.Commit == "" {
		objects, err := stagePublishFiles(root, *p, git)
		if err != nil {
			return err
		}
		if _, err := git("var", "GIT_AUTHOR_IDENT"); err != nil {
			return publishProbeError(err, "USER_SELECTION_REQUIRED", "Set Git user.name and user.email, then continue publication.")
		}
		tree, err := git("write-tree")
		if err != nil {
			return err
		}
		listed, err := git("ls-tree", "-r", "-z", string(tree))
		if err != nil {
			return err
		}
		entries := strings.Split(strings.TrimSuffix(string(listed), "\x00"), "\x00")
		if len(entries) != len(objects) {
			return domain.Fail("PLAN_STALE", "The Git index changed during preparation.")
		}
		for _, entry := range entries {
			header, name, ok := strings.Cut(entry, "\t")
			hash, exists := objects[name]
			if !ok || !exists || header != hash {
				return domain.Fail("PLAN_STALE", "The Git index changed during preparation.")
			}
		}
		commit, err := git("commit-tree", string(tree), "-m", "Initial commit")
		if err != nil {
			return err
		}
		p.Commit = string(commit)
		if err := save(); err != nil {
			return err
		}
	}
	_, err = git("update-ref", "refs/heads/main", p.Commit, strings.Repeat("0", 40))
	return err
}

func stagePublishFiles(root *os.Root, p PublishProject, git func(...string) ([]byte, error)) (map[string]string, error) {
	selected := make(map[string]PublishFile, len(p.Selected))
	for _, file := range p.Files {
		if slices.Contains(p.Selected, file.Path) {
			selected[file.Path] = file
		}
	}
	indexed, err := git("ls-files", "-z")
	if err != nil {
		return nil, err
	}
	for _, name := range strings.Split(strings.TrimSuffix(string(indexed), "\x00"), "\x00") {
		if _, ok := selected[name]; !ok && name != "" {
			return nil, domain.Fail("PLAN_STALE", "The Git index contains files outside the reviewed selection.")
		}
	}

	untracked, err := git("ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil, err
	}
	eligible := make(map[string]bool)
	for _, name := range strings.Split(string(untracked), "\x00") {
		eligible[name] = true
	}
	for _, name := range strings.Split(string(indexed), "\x00") {
		eligible[name] = true
	}
	for _, name := range p.Selected {
		if !eligible[name] {
			return nil, domain.Fail("PLAN_STALE", "A selected file is ignored or missing. Inspect the local ignore rules.")
		}
	}

	tmp, err := os.CreateTemp("", "warigari-publish-blob-")
	if err != nil {
		return nil, err
	}
	tempPath := tmp.Name()
	defer os.Remove(tempPath)
	if err := tmp.Close(); err != nil {
		return nil, err
	}
	objects := make(map[string]string, len(p.Selected))
	for _, name := range p.Selected {
		data, err := discovery.ReadFile(root, path.Join(p.Path, name), maxPublishFile)
		if err != nil || domain.Digest(data) != selected[name].Digest {
			return nil, domain.Fail("PLAN_STALE", "A reviewed file changed or is no longer readable.")
		}
		if err := os.WriteFile(tempPath, data, 0600); err != nil {
			return nil, err
		}
		hash, err := git("hash-object", "-w", "--no-filters", "--", tempPath)
		if err != nil {
			return nil, err
		}
		mode := "100644"
		if selected[name].Executable {
			mode = "100755"
		}
		if _, err := git("update-index", "--add", "--cacheinfo", mode, string(hash), name); err != nil {
			return nil, err
		}
		objects[name] = mode + " blob " + string(hash)
	}
	return objects, nil
}

func (s *Store) publishPlacement(ctx context.Context, root *os.Root, base domain.Snapshot, workspace string, p PublishProject) (domain.Snapshot, error) {
	target := domain.Clone(base)
	w, local := target.Find(workspace)
	if w == nil || local == nil {
		return target, domain.Fail("RESOURCE_NOT_FOUND", "The workspace root is unavailable.")
	}
	paths := domain.WorkspacePaths(*w)
	names := strings.Split(p.Path, "/")
	var parent *string
	added := map[string]bool{}
	for i, name := range names {
		if err := domain.PortableName(name); err != nil {
			return target, err
		}
		relative := strings.Join(names[:i+1], "/")
		identity, err := fileops.ID(root, relative)
		if err != nil || (i == len(names)-1 && identity != p.FolderIdentity) {
			return target, domain.Fail("PLAN_STALE", "A project directory or parent changed.")
		}
		digest := domain.Digest([]byte(identity))
		leaf := i == len(names)-1
		if !leaf {
			observed, err := discovery.Observe(ctx, root, relative)
			if err != nil || observed.Kind != "category" {
				return target, domain.Fail("GIT_STRUCTURE_UNSUPPORTED", "Select a project folder outside existing Git repositories.")
			}
		}
		id := ""
		for candidate, actual := range paths {
			if domain.Fold(actual) == domain.Fold(relative) {
				id = candidate
				break
			}
		}
		if id != "" && ((!leaf && editCategory(w, id) == nil) || (leaf && id != p.RepositoryID)) {
			return target, domain.Fail("BINDING_AMBIGUOUS", "A catalog entry already owns this location.")
		}
		for _, b := range local.Bindings {
			if domain.Fold(b.ActualPath) == domain.Fold(relative) && b.EntityID != id {
				return target, domain.Fail("BINDING_AMBIGUOUS", "A local binding already owns this location.")
			}
		}
		if id == "" {
			if leaf {
				id = p.RepositoryID
				w.Repositories = append(w.Repositories, domain.Repository{ID: id, CategoryID: parent, DirectoryName: name, GitHub: &domain.GitHub{Host: "github.com", Owner: p.Owner, Name: p.Name}})
			} else {
				id = domain.ID("cat")
				w.Categories = append(w.Categories, domain.Category{ID: id, ParentID: parent, Name: name})
			}
		}
		if b := binding(local, id); b != nil {
			if b.Orphaned || b.ActualPath != relative || !matchesDirectoryDigest(b, digest) {
				return target, domain.Fail("BINDING_AMBIGUOUS", "A registered folder has different placement or identity.")
			}
		} else {
			kind := "category"
			if leaf {
				kind = "repository"
			}
			local.Bindings = append(local.Bindings, domain.Binding{EntityID: id, Kind: kind, ActualPath: relative, DirectoryIdentity: &digest})
		}
		added[id] = true
		parent = &id
	}
	revision := target.CatalogRevision()
	for i := range local.Bindings {
		b := &local.Bindings[i]
		if added[b.EntityID] || (!b.Orphaned && local.TargetRevision != nil && b.AppliedRevision != nil && *b.AppliedRevision == *local.TargetRevision) {
			b.AppliedRevision = &revision
		}
	}
	local.TargetRevision = &revision
	target.Refresh()
	_, err := s.snapshotBytes(target)
	return target, err
}

func (s *Store) finishPublish(ctx context.Context, root *os.Root, workspace string, p PublishProject) error {
	return s.locked(ctx, true, func(data *os.Root) error {
		view, err := s.load(data, true)
		if err != nil {
			return err
		}
		if err := s.guardOperations(data, workspace); err != nil {
			return err
		}
		_, local := view.Snapshot.Find(workspace)
		if local == nil {
			return domain.Fail("PLAN_STALE", "The workspace changed after publication.")
		}
		_, evidence, err := VerifyRoot(local.Root, s.Directory, nil)
		if err != nil || evidence != p.RootEvidence {
			return domain.Fail("PLAN_STALE", "The workspace root changed after publication.")
		}
		gitID, err := fileops.ID(root, path.Join(p.Path, ".git"))
		if err != nil || gitID != p.GitIdentity {
			return domain.Fail("PLAN_STALE", "The checkout changed before registration.")
		}
		observed, err := discovery.Observe(ctx, root, p.Path)
		expected := &domain.GitHub{Host: "github.com", Owner: p.Owner, Name: p.Name}
		if err != nil || !observed.Registerable || observed.Kind != "repository" || !domain.SameGitHub(observed.GitHub, expected) {
			return domain.Fail("PLAN_STALE", "The published checkout no longer matches its GitHub repository.")
		}
		target, err := s.publishPlacement(ctx, root, view.Snapshot, workspace, p)
		if err != nil {
			return err
		}
		if target.Local.Revision == view.Snapshot.Local.Revision {
			return nil
		}
		return s.commit(data, view, target)
	})
}
