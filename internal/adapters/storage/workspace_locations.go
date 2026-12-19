package storage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"warigari/internal/adapters/discovery"
	"warigari/internal/adapters/fileops"
	"warigari/internal/adapters/gitremote"
	"warigari/internal/domain"
)

// Location evidence is local to one inspection. A shared remote never selects a checkout.
type LocationReport struct {
	Complete  bool                         `json:"complete"`
	Projects  []ProjectLocation            `json:"projects"`
	Checkouts map[string]*CheckoutLocation `json:"checkouts"`
	Linked    []LinkedLocation             `json:"linked"`
}

type ProjectLocation struct {
	ID        string   `json:"repositoryId"`
	Path      string   `json:"path"`
	Actual    string   `json:"actualPath,omitempty"`
	State     string   `json:"state"`
	Remote    string   `json:"remote,omitempty"`
	Paths     []string `json:"paths"`
	Reconnect []string `json:"reconnect"`
}

type CheckoutLocation struct {
	Blocked           string  `json:"blocked,omitempty"`
	DirectoryIdentity string  `json:"directoryIdentity"`
	Head              string  `json:"head,omitempty"`
	Branch            *string `json:"branch,omitempty"`
	Upstream          *string `json:"upstream,omitempty"`
	Dirty             *bool   `json:"dirty,omitempty"`
	Incoming          *int    `json:"incoming,omitempty"`
	Outgoing          *int    `json:"outgoing,omitempty"`
	Problem           string  `json:"problem,omitempty"`
	Bound             bool    `json:"bound"`
}

type LinkedLocation struct {
	Path   string `json:"path"`
	Main   string `json:"main,omitempty"`
	Head   string `json:"head,omitempty"`
	Branch string `json:"branch,omitempty"`
}

func (s *Store) compareLocations(ctx context.Context, w *domain.Workspace, local *domain.LocalWorkspace, selected []HealthProject) (*LocationReport, error) {
	canonical, evidence, err := VerifyRoot(local.Root, s.Directory, nil)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(canonical)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	identity, err := fileops.ID(root, ".")
	if err != nil || domain.Digest([]byte(identity)) != evidence {
		return nil, domain.Fail("PLAN_STALE", "Workspace root changed during comparison.")
	}
	data, err := os.OpenRoot(s.Directory)
	if err != nil {
		return nil, err
	}
	defer data.Close()
	report := &LocationReport{Checkouts: map[string]*CheckoutLocation{}, Linked: []LinkedLocation{}, Projects: []ProjectLocation{}}
	bindings := bindingsByID(local)
	repos := map[string]domain.Repository{}
	for _, repo := range w.Repositories {
		repos[repo.ID] = repo
	}
	wanted := map[string]bool{}
	bound := map[string]bool{}
	for _, b := range local.Bindings {
		bound[domain.Fold(b.ActualPath)] = true
	}
	var preferred []string
	for _, p := range selected {
		row := ProjectLocation{ID: p.ID, Path: p.Path, State: "unbound", Paths: []string{}, Reconnect: []string{}}
		repo := repos[p.ID]
		source, e := repositorySource(data, repo)
		if e != nil && gitProblemCode(e) != "PLAN_BLOCKED" {
			return nil, e
		}
		if e == nil {
			row.Remote = gitremote.ProjectKey(source.Origin)
		}
		if row.Remote != "" {
			wanted[row.Remote] = true
		}
		preferred = append(preferred, p.Path)
		if b := bindings[p.ID]; b != nil {
			row.Actual = b.ActualPath
			row.State = "mismatch"
			preferred = append(preferred, b.ActualPath)
			if e == nil && !b.Orphaned {
				if err := discovery.NoLinks(root, b.ActualPath, true); errors.Is(err, os.ErrNotExist) {
					row.State = "missing"
				} else if err == nil {
					c, ok := observeBoundCheckout(ctx, root, b, repo, gitLabProject(source.Origin), &s.restoreGitConfig)
					if ok {
						row.State = "verified"
						report.Checkouts[b.ActualPath] = &CheckoutLocation{DirectoryIdentity: c.DirectoryIdentity, Bound: true}
					}
				}
			}
		}
		report.Projects = append(report.Projects, row)
	}
	scan, err := discovery.ScanRestore(ctx, canonical, *w, *local, preferred, &s.restoreGitConfig)
	if err != nil {
		return nil, err
	}
	byRemote, linked := report.indexCandidates(scan, canonical, wanted, bound)
	paths := s.inspectLocationCopies(ctx, root, report)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	if len(linked) > 0 {
		s.matchLinkedLocations(ctx, canonical, report, linked, paths)
	}
	for i := range report.Projects {
		row := &report.Projects[i]
		row.Paths = append(row.Paths, byRemote[row.Remote]...)
		if row.State == "verified" && !slices.Contains(row.Paths, row.Actual) {
			row.Paths = append(row.Paths, row.Actual)
		}
		slices.Sort(row.Paths)
		for _, path := range row.Paths {
			item := report.Checkouts[path]
			if (row.State == "missing" || row.State == "unbound") && !item.Bound && item.Blocked == "" && restoreCommit.MatchString(item.Head) {
				row.Reconnect = append(row.Reconnect, path)
			}
		}
	}
	if _, latest, err := VerifyRoot(local.Root, s.Directory, nil); err != nil || latest != evidence {
		return nil, domain.Fail("PLAN_STALE", "Workspace root changed during comparison.")
	}
	return report, ctx.Err()
}

func (report *LocationReport) indexCandidates(scan discovery.Report, canonical string, wanted, bound map[string]bool) (map[string][]string, map[string]int) {
	report.Complete = scan.Complete
	byRemote := map[string][]string{}
	linked := map[string]int{}
	for _, c := range scan.Candidates {
		if c.Structure == "linked-worktree" {
			linked[filepath.Clean(filepath.Join(canonical, filepath.FromSlash(c.Path)))] = len(report.Linked)
			report.Linked = append(report.Linked, LinkedLocation{Path: c.Path})
			continue
		}
		if c.Kind != "repository" || c.DirectoryIdentity == "" {
			continue
		}
		keys := map[string]bool{}
		if c.Registerable {
			keys[gitremote.Key(c.GitHub, c.GitLab)] = true
		}
		for _, choice := range c.RemoteChoices() {
			keys[gitremote.Key(&choice.Repository, "")] = true
		}
		for _, choice := range c.GitLabChoices() {
			keys[gitremote.Key(nil, choice.Project)] = true
		}
		for key := range keys {
			if !wanted[key] {
				continue
			}
			byRemote[key] = append(byRemote[key], c.Path)
			report.Checkouts[c.Path] = &CheckoutLocation{DirectoryIdentity: c.DirectoryIdentity, Bound: bound[domain.Fold(c.Path)]}
		}
	}
	for _, row := range report.Projects {
		if row.State == "verified" && row.Remote != "" && !slices.Contains(byRemote[row.Remote], row.Actual) {
			byRemote[row.Remote] = append(byRemote[row.Remote], row.Actual)
		}
	}
	return byRemote, linked
}

func (s *Store) inspectLocationCopies(ctx context.Context, root *os.Root, report *LocationReport) []string {
	canonical := root.Name()
	paths := make([]string, 0, len(report.Checkouts))
	for path := range report.Checkouts {
		paths = append(paths, path)
	}
	slices.Sort(paths)
	runProbeBatch(ctx, len(paths), func(i int) {
		path := paths[i]
		item := report.Checkouts[path]
		if !verifiedRestoreDirectory(ctx, root, path, item.DirectoryIdentity) || discovery.NoLinks(root, path+"/.git", true) != nil {
			item.Problem = "PLAN_STALE"
			return
		}
		if !item.Bound {
			if _, err := fileops.InspectBinding(ctx, root, path); err != nil {
				item.Blocked = gitProblemCode(err)
			}
		}
		status, _ := s.gitClient().Status(ctx, filepath.Join(canonical, filepath.FromSlash(path)), "", nil)
		if status.Error != nil {
			item.Problem = status.Error.Code
		}
		if status.Head != "" {
			item.Head, item.Branch, item.Upstream = status.Head, status.Branch, status.Upstream
			item.Dirty, item.Incoming, item.Outgoing = &status.Dirty, status.Incoming, status.Outgoing
		}
	})
	return paths
}

func (s *Store) matchLinkedLocations(ctx context.Context, canonical string, report *LocationReport, linked map[string]int, paths []string) {
	for _, path := range paths {
		if ctx.Err() != nil {
			return
		}
		if report.Checkouts[path].Head == "" {
			continue
		}
		// Query only ordinary checkouts. Never follow a linked checkout's .git pointer.
		raw, e := s.gitClient().Git(ctx, filepath.Join(canonical, filepath.FromSlash(path)), "worktree", "list", "--porcelain", "-z")
		if e != nil {
			report.Complete = false
			continue
		}
		for _, record := range strings.Split(string(raw), "\x00\x00") {
			first, rest, _ := strings.Cut(record, "\x00")
			index, found := linked[filepath.Clean(strings.TrimPrefix(first, "worktree "))]
			if !found {
				continue
			}
			entry := &report.Linked[index]
			entry.Main = path
			for field := range strings.SplitSeq(rest, "\x00") {
				if head, ok := strings.CutPrefix(field, "HEAD "); ok {
					entry.Head = head
				}
				if branch, ok := strings.CutPrefix(field, "branch refs/heads/"); ok {
					entry.Branch = branch
				}
			}
		}
	}
}
