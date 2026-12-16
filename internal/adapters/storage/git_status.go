package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"sync"
	"warigari/internal/adapters/fileops"
	"warigari/internal/adapters/gitclient"
	"warigari/internal/domain"
)

func readGitCache(root *os.Root, id string) ([]byte, error) {
	if root == nil {
		return nil, nil
	}
	raw, err := read(root, "git-status/"+id+".json")
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return raw, err
}

func (s *Store) matchingGitStatus(raw []byte, id, identity string) (*gitclient.Status, error) {
	if raw == nil {
		return nil, nil
	}
	if err := s.checkDocument("git-cache", raw); err != nil {
		return nil, err
	}
	var cache gitCache
	_ = json.Unmarshal(raw, &cache)
	if cache.Status.RepositoryID != id {
		return nil, domain.Fail("SCHEMA_INVALID", "Cached repository ID mismatches its file.")
	}
	if cache.Identity != identity {
		return nil, nil
	}
	return &cache.Status, nil
}

func (s *Store) writeGitStatus(root *os.Root, status gitclient.Status, identity string) error {
	if err := directory(root, "git-status"); err != nil {
		return err
	}
	raw, _ := domain.Encode(gitCache{"warigari.git-cache", 1, identity, status})
	if err := s.checkDocument("git-cache", raw); err != nil {
		return err
	}
	return atomic(root, "git-status/"+status.RepositoryID+".json", raw)
}

func (s *Store) cacheGitResult(status gitclient.Status, identity string) gitclient.Status {
	err := s.locked(context.Background(), true, func(root *os.Root) error {
		return s.writeGitStatus(root, status, identity)
	})
	if err == nil {
		return status
	}
	// The operation already took effect. Only the cached observation failed.
	const message = "The repository status cache could not be saved."
	if status.State == "fresh" {
		status.State = "stale"
	}
	if status.Error == nil {
		status.Error = &domain.Diagnostic{Code: gitProblem(err).Code, Message: message}
	} else {
		status.Error = &domain.Diagnostic{Code: status.Error.Code, Message: status.Error.Message + " " + message}
	}
	return status
}

func (s *Store) publishGitObservation(ctx context.Context, status gitclient.Status, identity string, observedCache []byte) (gitclient.Status, error) {
	err := s.locked(ctx, true, func(root *os.Root) error {
		current, err := readGitCache(root, status.RepositoryID)
		if err != nil {
			return err
		}
		if (current == nil) == (observedCache == nil) && bytes.Equal(current, observedCache) {
			return s.writeGitStatus(root, status, identity)
		}
		latest, err := s.matchingGitStatus(current, status.RepositoryID, identity)
		if err != nil {
			return err
		}
		if latest == nil {
			return domain.Fail("PLAN_STALE", "The cached repository binding changed during status inspection.")
		}
		status = *latest
		return nil
	})
	return status, err
}
func (s *Store) GitStatus(ctx context.Context, workspace string, ids []string, all, cached bool) (map[string]any, error) {
	view, e := s.Load(ctx)
	if e != nil {
		return nil, e
	}
	w, local := view.Snapshot.Find(workspace)
	if w == nil || local == nil {
		return nil, domain.Fail("RESOURCE_NOT_FOUND", "Select an explicit configured workspace.")
	}
	if len(ids) > 128 {
		return nil, domain.Fail("INVALID_ARGUMENT", "Select at most 128 repositories.")
	}
	wholeWorkspace := all || len(ids) == 0
	var selected map[string]bool
	if wholeWorkspace {
		selected = make(map[string]bool, len(ids))
		for _, id := range ids {
			selected[id] = true
		}
		ids = append(make([]string, 0, len(w.Repositories)), ids...)
	}
	repositories := make(map[string]*domain.Repository, len(w.Repositories))
	for i := range w.Repositories {
		repository := &w.Repositories[i]
		repositories[repository.ID] = repository
		if wholeWorkspace && !selected[repository.ID] {
			ids = append(ids, repository.ID)
		}
	}
	for _, id := range ids {
		if repositories[id] == nil {
			return nil, domain.Fail("RESOURCE_NOT_FOUND", "A selected repository is outside this workspace.")
		}
	}
	bindings := make(map[string]*domain.Binding, len(local.Bindings))
	for i := range local.Bindings {
		b := &local.Bindings[i]
		bindings[b.EntityID] = b
	}
	root, e := os.OpenRoot(local.Root)
	if e != nil {
		return nil, e
	}
	defer root.Close()

	type statusJob struct {
		index         int
		id            string
		repository    domain.Repository
		gitlab        string
		path          string
		identity      string
		observedCache []byte
		previous      *gitclient.Status
		result        gitclient.Status
		needsPublish  bool
	}

	rows := make([]gitclient.Status, len(ids))
	jobs := make([]*statusJob, 0, len(ids))
	for i, id := range ids {
		if ctx.Err() != nil {
			return nil, domain.Fail("CANCELLED", "Repository status inspection was cancelled.")
		}
		rows[i] = gitclient.Unknown(id, domain.Fail("BINDING_AMBIGUOUS", "A verified local binding is required."))
		b := bindings[id]
		if b != nil && b.DirectoryIdentity != nil && !b.Orphaned {
			identity, err := fileops.ID(root, b.ActualPath)
			if err == nil && matchesNativeDirectoryIdentity(b, identity) {
				jobs = append(jobs, &statusJob{
					index:      i,
					id:         id,
					repository: *repositories[id],
					path:       b.ActualPath,
					identity:   identity,
				})
			}
		}
	}

	if len(jobs) > 0 {
		// Read all existing cache files under a single shared store lock.
		if err := s.locked(ctx, false, func(data *os.Root) error {
			for _, job := range jobs {
				raw, err := readGitCache(data, job.id)
				if err != nil {
					return err
				}
				job.gitlab, err = gitLabForRepository(data, job.repository)
				if err != nil {
					return err
				}
				job.observedCache = raw
			}
			return nil
		}); err != nil {
			return nil, err
		}
		for _, job := range jobs {
			previous, err := s.matchingGitStatus(job.observedCache, job.id, job.identity)
			if err != nil {
				return nil, err
			}
			job.previous = previous
		}
		if cached {
			for _, job := range jobs {
				if job.previous != nil {
					st := *job.previous
					st.State = "stale"
					rows[job.index] = st
				}
			}
		} else {
			workers := min(4, len(jobs))
			workCh := make(chan *statusJob, len(jobs))
			for _, job := range jobs {
				workCh <- job
			}
			close(workCh)
			var wg sync.WaitGroup
			for wIndex := 0; wIndex < workers; wIndex++ {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for job := range workCh {
						if ctx.Err() != nil {
							continue
						}
						t := GitTarget{Repository: job.repository, GitLab: job.gitlab, Path: job.path, Identity: job.identity}
						st, err := s.gitSafe(ctx, root, t)
						if err != nil && st.RepositoryID == "" {
							st = gitclient.Unknown(job.id, err)
						}
						if err == nil && job.previous != nil && job.previous.FetchedAt != nil &&
							st.Remote == job.previous.Remote && st.MergeRef == job.previous.MergeRef &&
							st.Upstream != nil && job.previous.Upstream != nil && *st.Upstream == *job.previous.Upstream {
							st = st.WithFetchTime(job.previous.FetchedAt)
						}
						if err != nil && job.previous != nil && st.State == "unavailable" && st.Head == "" {
							st = *job.previous
							st.State = "stale"
							st.Error = gitProblem(err)
						}
						job.result = st
						job.needsPublish = true
					}
				}()
			}
			wg.Wait()
			if ctx.Err() != nil {
				return nil, domain.Fail("CANCELLED", "Repository status inspection was cancelled.")
			}
			// Batch-publish all observations under a single exclusive store lock.
			if err := s.locked(ctx, true, func(data *os.Root) error {
				for _, job := range jobs {
					if !job.needsPublish {
						continue
					}
					current, err := readGitCache(data, job.id)
					if err != nil {
						return err
					}
					if (current == nil) == (job.observedCache == nil) && bytes.Equal(current, job.observedCache) {
						if job.previous != nil && reflect.DeepEqual(*job.previous, job.result) {
							rows[job.index] = job.result
							continue
						}
						if err := s.writeGitStatus(data, job.result, job.identity); err != nil {
							return err
						}
						rows[job.index] = job.result
						continue
					}
					latest, err := s.matchingGitStatus(current, job.id, job.identity)
					if err != nil {
						return err
					}
					if latest == nil {
						return domain.Fail("PLAN_STALE", "The cached repository binding changed during status inspection.")
					}
					rows[job.index] = *latest
				}
				return nil
			}); err != nil {
				return nil, err
			}
		}
	}

	incoming, outgoing, known := 0, 0, 0
	for _, st := range rows {
		if st.Incoming != nil && st.Outgoing != nil {
			incoming += *st.Incoming
			outgoing += *st.Outgoing
			known++
		}
	}
	return map[string]any{"workspaceId": workspace, "repositories": rows, "totals": map[string]any{"repositoryCount": len(rows), "knownCount": known, "unknownCount": len(rows) - known, "incomingKnown": incoming, "outgoingKnown": outgoing}}, nil
}
