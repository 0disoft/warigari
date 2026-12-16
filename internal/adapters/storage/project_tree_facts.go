package storage

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
)

type projectGitFact struct {
	observedAt string
	fetchedAt  *string
	problem    string
	branch     string
	incoming   *int
	outgoing   *int
	dirty      bool
}

func (f projectGitFact) matches(filter string) bool {
	switch filter {
	case "dirty":
		return f.dirty
	case "incoming":
		return f.incoming != nil && *f.incoming > 0
	case "outgoing":
		return f.outgoing != nil && *f.outgoing > 0
	default:
		return true
	}
}

type indexedProjectGitFact struct {
	projectGitFact
	identity string
	digest   [sha256.Size]byte
}

type projectGitFactsCache struct {
	mu      sync.Mutex
	stamp   string
	checked time.Time
	facts   map[string]indexedProjectGitFact
}

func (s *Store) projectGitFacts(ctx context.Context, index *projectTreeIndex, query ProjectTreeQuery) (map[string]projectGitFact, error) {
	needsGit := strings.TrimSpace(query.Search) != "" || query.GitFilter != "" ||
		(query.Sort != "" && query.Sort != "name")
	if !needsGit || len(index.linked) == 0 {
		return nil, nil
	}
	cached, err := s.readProjectGitFacts(ctx)
	if err != nil {
		return nil, err
	}
	facts := make(map[string]projectGitFact)
	for _, id := range index.linked {
		fact, ok := cached[id]
		if ok && matchesNativeDirectoryIdentity(index.items[id].binding, fact.identity) {
			facts[id] = fact.projectGitFact
		}
	}
	return facts, nil
}

func (s *Store) readProjectGitFacts(ctx context.Context) (map[string]indexedProjectGitFact, error) {
	cache := &s.projectFacts
	cache.mu.Lock()
	defer cache.mu.Unlock()
	root, err := os.OpenRoot(s.Directory)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := root.Lstat("git-status")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	stamp := workbenchStamp(info)
	now := time.Now()
	if stamp == cache.stamp && now.Sub(cache.checked) < workbenchDirectoryAudit {
		return cache.facts, nil
	}
	entries, err := list(root, "git-status")
	if err != nil {
		return nil, err
	}
	facts := make(map[string]indexedProjectGitFact, len(entries))
	readFact := func(entry os.DirEntry) (string, indexedProjectGitFact) {
		id, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok || !restoreRepositoryID.MatchString(id) {
			return "", indexedProjectGitFact{}
		}
		raw, err := readGitCache(root, id)
		// Reuse only validated observations with identical on-disk content.
		if err != nil || raw == nil {
			return "", indexedProjectGitFact{}
		}
		digest := sha256.Sum256(raw)
		if previous, ok := cache.facts[id]; ok && previous.digest == digest {
			return id, previous
		}
		var recorded gitCache
		if json.Unmarshal(raw, &recorded) != nil || recorded.Format != "warigari.git-cache" ||
			recorded.Version != 1 || recorded.Status.RepositoryID != id || s.checkDocument("git-cache", raw) != nil {
			return "", indexedProjectGitFact{}
		}
		status := &recorded.Status
		fact := projectGitFact{incoming: status.Incoming, outgoing: status.Outgoing, dirty: status.Dirty, observedAt: status.ObservedAt, fetchedAt: status.FetchedAt}
		if status.Error != nil {
			fact.problem = status.Error.Code
		}
		if status.Branch != nil {
			fact.branch = *status.Branch
		}
		return id, indexedProjectGitFact{fact, recorded.Identity, digest}
	}
	// Bound parallel disk reads and publish only after all readers have stopped.
	var workers sync.WaitGroup
	var mu sync.Mutex
	for chunk := range slices.Chunk(entries, max(1, (len(entries)+3)/4)) {
		workers.Go(func() {
			for _, entry := range chunk {
				if ctx.Err() != nil {
					return
				}
				if id, fact := readFact(entry); id != "" {
					mu.Lock()
					facts[id] = fact
					mu.Unlock()
				}
			}
		})
	}
	workers.Wait()
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cache.stamp, cache.checked, cache.facts = stamp, now, facts
	return facts, nil
}

func sortProjectText(items []*indexedProject, query ProjectTreeQuery, facts map[string]projectGitFact) {
	if len(items) < 2 {
		return
	}
	// Compute each key once without modifying the shared project index.
	type keyedProject struct {
		item *indexedProject
		key  string
	}
	rows := make([]keyedProject, len(items))
	for i, item := range items {
		value := item.repository.DirectoryName
		if query.Sort == "branch" {
			value = facts[item.repository.ID].branch
		}
		rows[i] = keyedProject{item, strings.ToLower(value)}
	}
	slices.SortStableFunc(rows, func(a, b keyedProject) int {
		if query.Descending {
			return strings.Compare(b.key, a.key)
		}
		return strings.Compare(a.key, b.key)
	})
	for i, row := range rows {
		items[i] = row.item
	}
}

func compareProjectRepositories(a, b *indexedProject, query ProjectTreeQuery, facts map[string]projectGitFact,
	observe func(*indexedProject) ProjectPlacement) int {
	repoA, repoB := a.repository, b.repository
	factA, factB := facts[repoA.ID], facts[repoB.ID]
	count := func(value *int) int {
		if value != nil {
			return *value
		}
		return -1
	}
	rank := func(item *indexedProject, fact projectGitFact) int {
		switch {
		case item.repository.ActualPath == nil:
			return 0
		case item.repository.Unapplied || observe(item).Unapplied:
			return 1
		case fact.dirty:
			return 2
		case fact.matches("incoming") || fact.matches("outgoing"):
			return 3
		default:
			return 4
		}
	}
	var result int
	switch query.Sort {
	case "incoming":
		result = cmp.Compare(count(factA.incoming), count(factB.incoming))
	case "outgoing":
		result = cmp.Compare(count(factA.outgoing), count(factB.outgoing))
	case "status":
		result = cmp.Compare(rank(a, factA), rank(b, factB))
	}
	if query.Descending {
		return -result
	}
	return result
}

func (index *projectTreeIndex) projectTags(archived map[string]bool, selected, search string) ([]ProjectTagCount, bool) {
	counts := make(map[string]int)
	for _, item := range index.repositories {
		if !archived[item.repository.ID] {
			for _, tag := range item.repository.Tags {
				counts[tag]++
			}
		}
	}
	tags := make([]ProjectTagCount, 0, len(counts))
	match := func(value string) int {
		if search == "" {
			return 0
		}
		value = strings.ToLower(value)
		if value == search {
			return 2
		}
		if strings.Contains(value, search) {
			return 1
		}
		return 0
	}
	for tag, count := range counts {
		if count > 1 || match(tag) > 0 {
			tags = append(tags, ProjectTagCount{tag, count})
		}
	}
	slices.SortFunc(tags, func(a, b ProjectTagCount) int {
		if order := cmp.Compare(match(b.Value), match(a.Value)); order != 0 {
			return order
		}
		if order := cmp.Compare(b.Count, a.Count); order != 0 {
			return order
		}
		return strings.Compare(a.Value, b.Value)
	})
	tags = tags[:min(len(tags), 12)]
	if count := counts[selected]; count != 0 && !slices.ContainsFunc(tags, func(tag ProjectTagCount) bool {
		return tag.Value == selected
	}) {
		tags = append(tags, ProjectTagCount{selected, count})
	}
	return tags, len(counts) != 0
}

type ActivityRow struct {
	ID         string  `json:"repositoryId"`
	Path       string  `json:"path"`
	Branch     string  `json:"branch,omitempty"`
	ObservedAt string  `json:"observedAt,omitempty"`
	FetchedAt  *string `json:"fetchedAt,omitempty"`
	Problem    string  `json:"errorCode,omitempty"`
	Dirty      bool    `json:"dirty"`
	Incoming   *int    `json:"incoming"`
	Outgoing   *int    `json:"outgoing"`
}

// ProjectActivity reads only recorded bindings and observations, never the checkouts.
func (s *Store) ProjectActivity(ctx context.Context, workspaceID string) ([]ActivityRow, error) {
	view, _, err := s.loadRestoreReview(ctx, workspaceID, "")
	if err != nil {
		return nil, err
	}
	workspace, local := view.Snapshot.Find(workspaceID)
	index := s.projectTree.describe(view, workspace, local)
	facts, err := s.readProjectGitFacts(ctx)
	if err != nil {
		return nil, err
	}
	rows := make([]ActivityRow, 0, len(index.linked))
	for _, id := range index.linked {
		item := index.items[id]
		row := ActivityRow{ID: id, Path: *item.repository.ActualPath}
		if fact, ok := facts[id]; ok && matchesNativeDirectoryIdentity(item.binding, fact.identity) {
			row = recordedActivity(id, row.Path, fact)
		}
		rows = append(rows, row)
	}
	return rows, nil
}

func recordedActivity(id, path string, fact indexedProjectGitFact) ActivityRow {
	return ActivityRow{ID: id, Path: path, Branch: fact.branch, ObservedAt: fact.observedAt, FetchedAt: fact.fetchedAt, Problem: fact.problem, Dirty: fact.dirty, Incoming: fact.incoming, Outgoing: fact.outgoing}
}
