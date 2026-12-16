package storage

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	syncatomic "sync/atomic"
	"time"
	"warigari/internal/adapters/discovery"
	"warigari/internal/adapters/fileops"
	"warigari/internal/adapters/gitclient"
	"warigari/internal/adapters/gitremote"
	"warigari/internal/domain"
)

func cloneStagePath(operationID, repositoryID string) string {
	// Git for Windows limits the length of the absolute Git directory even with core.longpaths.
	digest := strings.TrimPrefix(domain.Digest([]byte(operationID+"/"+repositoryID)), "sha256:")
	return cloneStages + "/" + digest[:32]
}

func (s *Store) cloneGitItem(ctx context.Context, root *os.Root, b GitBatch, index int) GitItem {
	t := b.Plan.Targets[index]
	item := GitItem{EntityID: t.Repository.ID, State: "failed"}
	fail := func(e error) GitItem {
		item.Error = gitProblem(e)
		if item.Error.Code == "CANCELLED" {
			item.State = "cancelled"
		}
		return item
	}
	if e := s.internalDirectory(root, cloneStages); e != nil {
		return fail(e)
	}
	stage := cloneStagePath(b.ID, t.Repository.ID)
	if e := root.Mkdir(filepath.FromSlash(stage), 0700); e != nil {
		return fail(e)
	}
	identity, e := fileops.ID(root, stage)
	if e != nil {
		return fail(e)
	}
	item.StageIdentity = identity
	if _, e = s.updateGit(ctx, b.ID, func(v *GitBatch) error { v.Items[index].StageIdentity = identity; return nil }); e != nil {
		return fail(e)
	}
	url := gitremote.CloneURL(t.Repository.GitHub, t.GitLab, argString(b.Plan.Arguments, "transport"))
	if url == "" {
		return fail(domain.Fail("GIT_STRUCTURE_UNSUPPORTED", "The Git clone source is unavailable."))
	}
	directory := filepath.Join(root.Name(), filepath.FromSlash(stage))
	revision := argString(b.Plan.Arguments, "checkoutRevision")
	upstream := argString(b.Plan.Arguments, "expectedUpstream")
	var upstreamURL string
	if upstream != "" {
		upstreamURL = gitremote.ProjectURL(gitremote.ParseKey(upstream), argString(b.Plan.Arguments, "transport"))
		if !restoreCommit.MatchString(revision) || upstreamURL == "" {
			return fail(domain.Fail("PLAN_STALE", "The reviewed upstream or commit cannot be fetched."))
		}
	}
	var shared bool
	if b.Plan.Offline {
		seed, ok := ctx.Value(offlineSeedKey{}).(string)
		if !ok || seed == "" {
			return fail(offlineInvalid())
		}
		shared, e = s.copyProfileObjects(ctx, root, stage, identity, seed, url, revision)
		if e == nil && !shared {
			return fail(domain.Fail("GIT_FAILED", "Could not stage verified offline objects."))
		}
	} else {
		shared, e = s.stageSharedProfileObjects(ctx, root, stage, identity, b, t, url, upstreamURL, revision)
	}
	if e != nil {
		return fail(e)
	}
	cancelled := domain.Fail("CANCELLED", "The clone was cancelled before placement. The staged files were preserved.")
	if ctx.Err() != nil {
		return fail(cancelled)
	}
	arguments := []string{"clone", "--no-hardlinks", "--no-local", "--no-recurse-submodules", "--template="}
	branch := argString(b.Plan.Arguments, "branch")
	if revision != "" {
		arguments = append(arguments, "--no-checkout")
	} else if branch != "" {
		arguments = append(arguments, "--branch="+branch)
	}
	if !shared {
		if _, e = s.gitClient().Git(ctx, directory, append(arguments, "--", url, ".")...); e != nil {
			return fail(e)
		}
		if upstreamURL != "" {
			if _, e = s.gitClient().Git(ctx, directory, "fetch", "--no-tags", "--no-recurse-submodules", "--", upstreamURL, revision); e != nil {
				return fail(e)
			}
		}
		if total, ok := ctx.Value(setupPackKey{}).(*syncatomic.Int64); ok {
			total.Add(measurePacks(filepath.Join(directory, ".git", "objects", "pack")))
		}
		if traffic, ok := ctx.Value(profileTrafficKey{}).(*profileTraffic); ok {
			traffic.PackBytes += measurePacks(filepath.Join(directory, ".git", "objects", "pack"))
		}
	}
	if revision != "" {
		if e = s.checkoutRestoreRevision(ctx, directory, revision); e != nil {
			return fail(e)
		}
	}
	if err := s.verifyCloneBranch(ctx, directory, branch); err != nil {
		return fail(err)
	}
	observed, e := discovery.Observe(ctx, root, stage)
	if ctx.Err() != nil {
		return fail(cancelled)
	}
	if e != nil || !observedRemoteMatches(observed, t.Repository, t.GitLab) {
		return fail(domain.Fail("BINDING_AMBIGUOUS", "The staged clone identity could not be verified; it was preserved in reserved storage."))
	}
	e = s.locked(ctx, true, func(data *os.Root) error {
		current, e := s.readGitBatchFile(data, b.ID)
		if e != nil {
			return e
		}
		if current.Cancel || ctx.Err() != nil {
			return cancelled
		}
		view, e := s.load(data, true)
		if e != nil {
			return e
		}
		w, local := view.Snapshot.Find(b.Plan.Plan.WorkspaceID)
		if w == nil || local == nil || local.Root != b.Plan.Root {
			return domain.Fail("PLAN_STALE", "Workspace settings changed during clone.")
		}
		if view.Snapshot.CatalogRevision() != b.Plan.Plan.CatalogRevision && editRepo(w, t.Repository.ID) == nil { // Another item in this same batch may already have committed.
			known := false
			for _, r := range w.Repositories {
				for _, expected := range b.Plan.Targets {
					if r.ID == expected.Repository.ID {
						known = true
					}
				}
			}
			if !known {
				return domain.Fail("PLAN_STALE", "Catalog changed during clone.")
			}
		}
		alternate := argString(b.Plan.Arguments, "alternateName") != ""
		if !alternate && binding(local, t.Repository.ID) != nil {
			return domain.Fail("PATH_CONFLICT", "A binding appeared during cloning.")
		}
		if err := checkRegisteredCloneSource(data, w, b.Plan, t); err != nil {
			return err
		}
		if argString(b.Plan.Arguments, "gitlab") != "" && editRepo(w, t.Repository.ID) != nil {
			return domain.Fail("PLAN_STALE", "The new GitLab placement appeared during the clone.")
		}
		if editRepo(w, t.Repository.ID) == nil {
			w.Repositories = append(w.Repositories, cloneDraftRepository(b.Plan, t))
		}
		if e = s.Validator.CheckTyped("catalog", view.Snapshot.Catalog, nil); e != nil {
			return e
		}
		desired := domain.WorkspacePaths(*w)
		if pinnedClonePath(b.Plan.Arguments, desired[t.Repository.ID]) != t.Path {
			return domain.Fail("PLAN_STALE", "The catalog clone destination changed.")
		}
		if alternate {
			if e := alternateCloneAvailable(local, desired, t.Path); e != nil {
				return e
			}
		}
		if e = s.publishClone(ctx, data, root, current, index, &item, local, cloneCategoryPaths(w, desired), stage); e != nil {
			return e
		}
		return s.bindCloned(data, view, b, t, item)
	})
	if e != nil {
		return fail(e)
	}
	item.Published = true
	now := time.Now().UTC().Format(time.RFC3339Nano)
	st, _ := s.gitClient().Status(ctx, filepath.Join(root.Name(), filepath.FromSlash(t.Path)), t.Repository.ID, &now)
	if argString(b.Plan.Arguments, "alternateName") == "" {
		st = s.cacheGitResult(st, identity)
	}
	item.Status = &st
	item.State = "succeeded"
	return item
}
func (s *Store) bindCloned(data *os.Root, view View, b GitBatch, t GitTarget, item GitItem) error {
	if argString(b.Plan.Arguments, "alternateName") != "" {
		return nil
	}
	target := domain.Clone(view.Snapshot)
	w, local := target.Find(b.Plan.Plan.WorkspaceID)
	if w == nil || local == nil || local.Root != b.Plan.Root {
		return domain.Fail("PLAN_STALE", "Clone metadata root changed.")
	}
	if editRepo(w, t.Repository.ID) == nil {
		w.Repositories = append(w.Repositories, cloneDraftRepository(b.Plan, t))
	}
	if old := binding(local, t.Repository.ID); old != nil {
		if old.ActualPath == t.Path && matchesNativeDirectoryIdentity(old, item.StageIdentity) {
			return nil
		}
		return domain.Fail("BINDING_AMBIGUOUS", "Another clone binding exists.")
	}
	if err := saveCloneGitLabMapping(data, b.Plan, t, target.Catalog.Version); err != nil {
		return err
	}
	revision := target.CatalogRevision()
	oldRevision := local.TargetRevision
	for i := range local.Bindings {
		if local.Bindings[i].AppliedRevision != nil && oldRevision != nil && *local.Bindings[i].AppliedRevision == *oldRevision {
			local.Bindings[i].AppliedRevision = &revision
		}
	}
	if err := bindCloneParents(local, cloneCategoryPaths(w, domain.WorkspacePaths(*w)), t, item.ParentStageIdentities, revision); err != nil {
		return err
	}
	hash := domain.Digest([]byte(item.StageIdentity))
	local.Bindings = append(local.Bindings, domain.Binding{EntityID: t.Repository.ID, Kind: "repository", ActualPath: t.Path, DirectoryIdentity: &hash, AppliedRevision: &revision})
	local.TargetRevision = &revision
	target.Refresh()
	if e := s.compactReceiptHistory(data, &target); e != nil {
		return e
	}
	return s.commit(data, view, target)
}

type gitCache struct {
	Format   string           `json:"format"`
	Version  int              `json:"schemaVersion"`
	Identity string           `json:"identity"`
	Status   gitclient.Status `json:"status"`
}
