package storage

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"warigari/internal/adapters/fileops"
	"warigari/internal/adapters/gitremote"
	"warigari/internal/domain"
)

const restoreProbeWorkers = 4

type RestoreCaptureItem struct {
	RepositoryID string             `json:"repositoryId"`
	Path         string             `json:"path,omitempty"`
	State        string             `json:"state"`
	Problem      *domain.Diagnostic `json:"problem,omitempty"`
}

type RestoreCapture struct {
	Transport string               `json:"transport"`
	Manifest  RestoreManifest      `json:"manifest"`
	Projects  []RestoreCaptureItem `json:"projects"`
}

type restoreCaptureCheck struct {
	index   int
	remote  int
	pin     RestorePin
	repo    domain.Repository
	binding *domain.Binding
	gitlab  string
}

type restoreRemoteProbe struct {
	url  string
	tips map[string]bool
	err  error
}

func (s *Store) CaptureRestoreManifest(ctx context.Context, workspaceID string, ids []string) (RestoreManifest, error) {
	return s.CaptureRestoreManifestWithTransport(ctx, workspaceID, ids, "")
}

func (s *Store) CaptureRestoreManifestWithTransport(ctx context.Context, workspaceID string, ids []string, transport string) (RestoreManifest, error) {
	report, err := s.CaptureRestore(ctx, workspaceID, ids, transport)
	if err == nil {
		for _, project := range report.Projects {
			if project.Problem != nil {
				return report.Manifest, domain.Fail(project.Problem.Code, project.Problem.Message)
			}
		}
	}
	return report.Manifest, err
}

func (s *Store) CaptureRestore(ctx context.Context, workspaceID string, ids []string, transport string) (RestoreCapture, error) {
	return s.captureRestore(ctx, workspaceID, ids, transport, nil)
}

func (s *Store) captureRestore(ctx context.Context, workspaceID string, ids []string, transport string, handoff *Handoff) (RestoreCapture, error) {
	pinTransport := transport
	if transport == "" {
		transport = "https"
	}
	report := RestoreCapture{Transport: transport,
		Manifest: RestoreManifest{Format: restoreManifestFormat, Version: 1, Entries: []RestorePin{}},
		Projects: make([]RestoreCaptureItem, 0, len(ids))}
	if (transport != "https" && transport != "ssh") || len(ids) == 0 || len(ids) > gitPlanTargetLimit {
		return report, domain.Fail("INVALID_ARGUMENT", "Select up to 128 repositories and use HTTPS or SSH.")
	}
	view, _, err := s.loadRestoreReview(ctx, workspaceID, "")
	if err != nil {
		return report, err
	}
	report.Manifest.Version = view.Snapshot.Catalog.Version
	workspace, local := view.Snapshot.Find(workspaceID)
	root, err := restoreRoot(local, s.Directory)
	if err != nil {
		return report, err
	}
	defer root.Close()
	rootIdentity, err := fileops.ID(root, ".")
	if err != nil {
		return report, err
	}
	data, err := os.OpenRoot(s.Directory)
	if err != nil {
		return report, err
	}
	defer data.Close()
	paths, bindings := domain.WorkspacePaths(*workspace), bindingsByID(local)
	repositories := make(map[string]domain.Repository, len(workspace.Repositories))
	for _, repo := range workspace.Repositories {
		repositories[repo.ID] = repo
	}
	seen := map[string]bool{}
	group := map[string]int{}
	var checks []restoreCaptureCheck
	var probes []restoreRemoteProbe
	for i, id := range ids {
		if seen[id] {
			return report, domain.Fail("INVALID_ARGUMENT", "Capture each selected repository once.")
		}
		seen[id] = true
		item := RestoreCaptureItem{RepositoryID: id, Path: paths[id], State: "unverified"}
		check, url, err := s.prepareRestoreCapture(ctx, data, root, repositories[id], bindings[id], item.Path, transport)
		item.Problem = gitProblem(err)
		report.Projects = append(report.Projects, item)
		if err == nil {
			if report.Manifest.Version == 2 {
				source := domain.RepositorySourceFor(repositories[id])
				check.pin.RepositoryID, check.pin.PlacementID, check.pin.SourceID = "", id, source.ID
			}
			index, present := group[url]
			if !present {
				index = len(probes)
				group[url] = index
				probes = append(probes, restoreRemoteProbe{url: url})
			}
			check.index, check.remote, check.pin.Transport = i, index, pinTransport
			checks = append(checks, check)
		}
		if ctx.Err() != nil {
			return report, domain.Fail("CANCELLED", "Restore commit verification was cancelled.")
		}
	}

	s.probeRestoreRemotes(ctx, probes)
	checkCheckoutBatch(ctx, len(checks), func(i int) {
		check := checks[i]
		probe := probes[check.remote]
		err := probe.err
		if err == nil {
			err = s.checkAdvertisedRestoreCommit(ctx, root, check, probe.tips)
		}
		row := &report.Projects[check.index]
		if handoff != nil {
			handoff.Projects[check.index] = s.handoffObservation(ctx, root, check, err)
		}
		if err != nil {
			row.Problem = gitProblem(err)
			return
		}
		row.State = "verified"
	})
	for _, check := range checks {
		if report.Projects[check.index].State == "verified" {
			report.Manifest.Entries = append(report.Manifest.Entries, check.pin)
		}
	}
	if ctx.Err() != nil {
		return report, domain.Fail("CANCELLED", "Restore commit verification was cancelled.")
	}
	current, _, err := s.loadRestoreReview(ctx, workspaceID, "")
	if err != nil {
		return report, err
	}
	_, observedIdentity, err := VerifyRoot(local.Root, s.Directory, nil)
	if err != nil || observedIdentity != domain.Digest([]byte(rootIdentity)) ||
		current.Snapshot.CatalogRevision() != view.Snapshot.CatalogRevision() || current.Snapshot.Local.Revision != view.Snapshot.Local.Revision {
		return report, domain.Fail("PLAN_STALE", "The workspace changed while capturing restore commits.")
	}
	return report, nil
}

// Check independent checkouts with bounded Git concurrency. Each worker owns
// one output slot at a time. Callers aggregate in selection order after Wait.
func checkCheckoutBatch(ctx context.Context, count int, check func(int)) {
	if count <= 1 {
		if count == 1 && ctx.Err() == nil {
			check(0)
		}
		return
	}
	jobs := make(chan int, count)
	for i := range count {
		jobs <- i
	}
	close(jobs)
	var workers sync.WaitGroup
	for range min(restoreProbeWorkers, count) {
		workers.Go(func() {
			for i := range jobs {
				if ctx.Err() != nil {
					return
				}
				check(i)
			}
		})
	}
	workers.Wait()
}

func (s *Store) prepareRestoreCapture(ctx context.Context, data, root *os.Root, repo domain.Repository, binding *domain.Binding, path, transport string) (restoreCaptureCheck, string, error) {
	check := restoreCaptureCheck{repo: repo, binding: binding}
	if repo.ID == "" || binding == nil {
		return check, "", domain.Fail("BINDING_AMBIGUOUS", "Select bound repositories with verified checkouts to capture commits.")
	}
	gitlab, err := gitLabForRepository(data, repo)
	if err != nil {
		return check, "", err
	}
	url := gitremote.CloneURL(repo.GitHub, gitlab, transport)
	if url == "" || !repositoryBindingVerified(ctx, root, binding, repo, gitlab, &s.restoreGitConfig) {
		return check, "", domain.Fail("BINDING_AMBIGUOUS", "A selected checkout or its remote could not be verified.")
	}
	directory := filepath.Join(root.Name(), filepath.FromSlash(binding.ActualPath))
	head, err := s.gitClient().Git(ctx, directory, "rev-parse", "--verify", "HEAD")
	if err != nil {
		return check, "", err
	}
	if !restoreCommit.Match(head) {
		return check, "", domain.Fail("GIT_FAILED", "A selected checkout has no complete commit identity.")
	}
	check.gitlab = gitlab
	check.pin = RestorePin{RepositoryID: repo.ID, Path: path, Remote: gitremote.Key(repo.GitHub, gitlab), Revision: string(head)}
	return check, url, nil
}

// Probes run outside the checkout and the store lock. Each distinct transport
// URL is advertised once; each checkout proves its own commit reachability.
func (s *Store) probeRestoreRemotes(ctx context.Context, probes []restoreRemoteProbe) {
	tasks := make(chan int, len(probes))
	for i := range probes {
		tasks <- i
	}
	close(tasks)
	git := s.gitClient()
	var workers sync.WaitGroup
	for range min(restoreProbeWorkers, len(probes)) {
		workers.Go(func() {
			for index := range tasks {
				if ctx.Err() != nil {
					return
				}
				probe := &probes[index]
				output, err := git.Git(ctx, s.Directory, "ls-remote", "--heads", "--tags", "--", probe.url)
				probe.err = err
				if err == nil {
					probe.tips = map[string]bool{}
					for line := range strings.SplitSeq(string(output), "\n") {
						if tip, _, ok := strings.Cut(line, "\t"); ok && restoreCommit.MatchString(tip) {
							probe.tips[tip] = true
						}
					}
				}
			}
		})
	}
	workers.Wait()
}

func (s *Store) checkAdvertisedRestoreCommit(ctx context.Context, root *os.Root, check restoreCaptureCheck, tips map[string]bool) error {
	head := check.pin.Revision
	path := check.binding.ActualPath
	if !tips[head] {
		known, err := s.gitClient().Git(ctx, filepath.Join(root.Name(), filepath.FromSlash(path)), "for-each-ref",
			"--contains="+head, "--format=%(objectname)", "refs/remotes", "refs/tags")
		if err != nil {
			return err
		}
		reachable := false
		for _, tip := range strings.Fields(string(known)) {
			reachable = reachable || tips[tip]
		}
		if !reachable {
			return domain.Fail("RESOURCE_NOT_FOUND", "The commit could not be verified in an advertised branch or tag. Fetch the registered remote and review its published history.")
		}
	}
	data, err := os.OpenRoot(s.Directory)
	if err != nil {
		return err
	}
	defer data.Close()
	mapping, err := gitLabForRepository(data, check.repo)
	if err != nil {
		return err
	}
	if mapping != check.gitlab || !repositoryBindingVerified(ctx, root, check.binding, check.repo, check.gitlab, &s.restoreGitConfig) {
		return domain.Fail("PLAN_STALE", "The selected checkout or its remote changed during commit verification.")
	}
	return s.verifyCheckoutCommit(ctx, root, path, head)
}
