package storage

import (
	"context"
	"os"
	"slices"
	"strings"
	"sync"

	"warigari/internal/domain"
)

const projectTreePageSize = 40

type ProjectTreeQuery struct {
	View       string   `json:"view"`
	Search     string   `json:"search"`
	Tag        string   `json:"tag"`
	Attention  bool     `json:"attention"`
	GitFilter  string   `json:"gitFilter"`
	Sort       string   `json:"sort"`
	Descending bool     `json:"descending"`
	Page       int      `json:"page"`
	Collapsed  bool     `json:"collapsed"`
	Folded     []string `json:"folded"`
	Archived   []string `json:"archived"`
	Selected   []string `json:"selected"`
	Focus      string   `json:"focus"`
}

type ProjectPlacement struct {
	ID               string  `json:"id"`
	DesiredPath      string  `json:"desiredPath"`
	ActualPath       *string `json:"actualPath"`
	IdentityVerified bool    `json:"identityVerified"`
	Unapplied        bool    `json:"unapplied"`
}

type ProjectCategory struct {
	ProjectPlacement
	Name     string  `json:"name"`
	ParentID *string `json:"parentId"`
}

type ProjectRepository struct {
	ProjectPlacement
	DirectoryName string         `json:"directoryName"`
	CategoryID    *string        `json:"categoryId"`
	GitHub        *domain.GitHub `json:"github"`
	Tags          []string       `json:"tags,omitempty"`
	Description   string         `json:"description,omitempty"`
}

type ProjectTreeRow struct {
	Kind        string             `json:"kind"`
	Depth       int                `json:"depth"`
	HasChildren bool               `json:"hasChildren,omitempty"`
	Category    *ProjectCategory   `json:"category,omitempty"`
	Repository  *ProjectRepository `json:"repository,omitempty"`
}

type ProjectTagCount struct {
	Value string `json:"value"`
	Count int    `json:"count"`
}

type ProjectTreePage struct {
	Page            int               `json:"page"`
	PageCount       int               `json:"pageCount"`
	PageSize        int               `json:"pageSize"`
	Total           int               `json:"total"`
	RepositoryCount int               `json:"repositoryCount"`
	LinkedCount     int               `json:"linkedCount"`
	HasGitHub       bool              `json:"hasGitHub"`
	HasTags         bool              `json:"hasTags"`
	Tags            []ProjectTagCount `json:"tags"`
	Rows            []ProjectTreeRow  `json:"rows"`
	Ancestors       []ProjectCategory `json:"ancestors"`
	Selected        []string          `json:"selected"`
	SelectedLinked  []string          `json:"selectedLinked"`
	CanExpand       bool              `json:"canExpand"`
	CanCollapse     bool              `json:"canCollapse"`
	FocusParents    []string          `json:"focusParents"`
}

type ProjectTreeOptions struct {
	Categories   []ProjectCategory   `json:"categories"`
	Repositories []ProjectRepository `json:"repositories"`
}

type indexedProject struct {
	category   *ProjectCategory
	repository *ProjectRepository
	binding    *domain.Binding
	search     string
}

func (p *indexedProject) placement() ProjectPlacement {
	if p.category != nil {
		return p.category.ProjectPlacement
	}
	return p.repository.ProjectPlacement
}

func (p *indexedProject) parent() string {
	var parent *string
	if p.category != nil {
		parent = p.category.ParentID
	} else {
		parent = p.repository.CategoryID
	}
	if parent != nil {
		return *parent
	}
	return ""
}

type projectTreeIndex struct {
	root         string
	categories   []*indexedProject
	repositories []*indexedProject
	children     map[string][]*indexedProject
	items        map[string]*indexedProject
	linked       []string
	hasGitHub    bool
}

type projectTreeCache struct {
	mu      sync.Mutex
	digest  string
	indexes map[string]*projectTreeIndex
	order   []string
}

func (s *Store) ProjectTree(ctx context.Context, workspaceID string, query ProjectTreeQuery) (any, error) {
	view, err := s.Load(ctx)
	if err != nil {
		return nil, err
	}
	workspace, local := view.Snapshot.Find(workspaceID)
	if workspace == nil || local == nil {
		return nil, domain.Fail("RESOURCE_NOT_FOUND", "Select a workspace with a local folder.")
	}
	index := s.projectTree.describe(view, workspace, local)
	switch query.View {
	case "categories", "clone":
		options := ProjectTreeOptions{Categories: make([]ProjectCategory, 0, len(index.categories)), Repositories: []ProjectRepository{}}
		for _, item := range index.categories {
			options.Categories = append(options.Categories, *item.category)
		}
		if query.View == "clone" {
			for _, item := range index.repositories {
				if item.repository.GitHub != nil {
					options.Repositories = append(options.Repositories, *item.repository)
				}
			}
		}
		return options, nil
	case "linked":
		return map[string][]string{"repositoryIds": index.linked}, nil
	default:
		facts, err := s.projectGitFacts(ctx, index, query)
		if err != nil {
			return nil, err
		}
		return index.page(ctx, query, facts, placementIdentityVerified)
	}
}

func (cache *projectTreeCache) describe(view View, workspace *domain.Workspace, local *domain.LocalWorkspace) *projectTreeIndex {
	if view.Digest == nil {
		return indexProjectTree(workspace, local)
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.indexes == nil || cache.digest != *view.Digest {
		cache.digest = *view.Digest
		cache.indexes = make(map[string]*projectTreeIndex)
		cache.order = nil
	}
	if hit := cache.indexes[workspace.ID]; hit != nil {
		return hit
	}
	if len(cache.order) == 4 {
		delete(cache.indexes, cache.order[0])
		cache.order = cache.order[1:]
	}
	index := indexProjectTree(workspace, local)
	cache.order = append(cache.order, workspace.ID)
	cache.indexes[workspace.ID] = index
	return index
}

// The index holds catalog data and recorded bindings. Every displayed identity
// is still checked against the workspace at read time.
func indexProjectTree(workspace *domain.Workspace, local *domain.LocalWorkspace) *projectTreeIndex {
	index := &projectTreeIndex{
		root: local.Root, children: make(map[string][]*indexedProject),
		items: make(map[string]*indexedProject), linked: []string{},
	}
	paths, bindings := domain.WorkspacePaths(*workspace), bindingsByID(local)
	add := func(item *indexedProject) {
		id, parent := item.placement().ID, item.parent()
		index.items[id] = item
		index.children[parent] = append(index.children[parent], item)
	}
	for _, c := range workspace.Categories {
		b := bindings[c.ID]
		p := recordedProjectPlacement(c.ID, paths[c.ID], b, local)
		item := &indexedProject{category: &ProjectCategory{p, c.Name, c.ParentID}, binding: b,
			search: projectSearchText(p, nil)}
		index.categories = append(index.categories, item)
		add(item)
	}
	for _, r := range workspace.Repositories {
		b := bindings[r.ID]
		p := recordedProjectPlacement(r.ID, paths[r.ID], b, local)
		row := &ProjectRepository{p, r.DirectoryName, r.CategoryID, r.GitHub, r.Tags, r.Description}
		item := &indexedProject{repository: row, binding: b, search: projectSearchText(p, row)}
		index.repositories = append(index.repositories, item)
		if p.ActualPath != nil {
			index.linked = append(index.linked, r.ID)
		}
		index.hasGitHub = index.hasGitHub || (r.GitHub != nil && strings.EqualFold(r.GitHub.Host, "github.com"))
		add(item)
	}
	return index
}

func recordedProjectPlacement(id, desired string, b *domain.Binding, local *domain.LocalWorkspace) ProjectPlacement {
	p := ProjectPlacement{ID: id, DesiredPath: desired, Unapplied: true}
	if b != nil {
		p.ActualPath = &b.ActualPath
		p.Unapplied = !hasRecordedPlacement(b, desired) || b.DirectoryIdentity == nil ||
			b.Orphaned || local.TargetRevision == nil || *b.AppliedRevision != *local.TargetRevision
	}
	return p
}

func projectSearchText(p ProjectPlacement, repo *ProjectRepository) string {
	parts := []string{p.DesiredPath}
	if p.ActualPath != nil {
		parts = append(parts, *p.ActualPath)
	}
	if repo != nil {
		parts = append(parts, repo.Description)
		if repo.GitHub != nil {
			parts = append(parts, repo.GitHub.Owner+"/"+repo.GitHub.Name)
		}
		parts = append(parts, repo.Tags...)
	}
	return strings.ToLower(strings.Join(parts, "\x00"))
}

type projectTreeNode struct {
	item        *indexedProject
	depth       int
	hasChildren bool
}

func (index *projectTreeIndex) page(ctx context.Context, query ProjectTreeQuery, facts map[string]projectGitFact,
	verify func(*os.Root, *domain.Binding) bool) (ProjectTreePage, error) {
	result := ProjectTreePage{
		PageSize: projectTreePageSize, RepositoryCount: len(index.repositories), LinkedCount: len(index.linked),
		HasGitHub: index.hasGitHub, Rows: []ProjectTreeRow{}, Ancestors: []ProjectCategory{},
		Selected: []string{}, SelectedLinked: []string{}, FocusParents: []string{},
	}
	root, err := os.OpenRoot(index.root)
	if err == nil {
		defer root.Close()
	}
	placements := make(map[string]ProjectPlacement)
	observe := func(item *indexedProject) ProjectPlacement {
		p := item.placement()
		if cached, ok := placements[p.ID]; ok {
			return cached
		}
		p.IdentityVerified = item.binding != nil && item.binding.DirectoryIdentity != nil && verify(root, item.binding)
		p.Unapplied = p.Unapplied || !p.IdentityVerified
		placements[p.ID] = p
		return p
	}

	archived, folded := projectIDSet(query.Archived), projectIDSet(query.Folded)
	search := strings.ToLower(strings.TrimSpace(query.Search))
	result.Tags, result.HasTags = index.projectTags(archived, query.Tag, search)
	for _, id := range query.Selected {
		if item := index.items[id]; item != nil && item.repository != nil {
			result.Selected = append(result.Selected, id)
			if item.repository.ActualPath != nil {
				result.SelectedLinked = append(result.SelectedLinked, id)
			}
		}
	}
	if item := index.items[query.Focus]; item != nil && item.repository != nil {
		for parent := item.parent(); parent != ""; parent = index.items[parent].parent() {
			result.FocusParents = append(result.FocusParents, parent)
			folded[parent] = query.Collapsed
		}
	}
	unfiltered := search == "" && query.Tag == "" && query.GitFilter == "" && !query.Attention && len(archived) == 0
	matches := func(item *indexedProject) bool {
		if ctx.Err() != nil {
			return false
		}
		if unfiltered {
			return true
		}
		id := item.placement().ID
		fact := facts[id]
		if !strings.Contains(item.search, search) && !strings.Contains(strings.ToLower(fact.branch), search) {
			return false
		}
		if item.repository == nil {
			if query.Tag != "" || query.GitFilter != "" {
				return false
			}
		} else if archived[id] || (query.Tag != "" && !slices.Contains(item.repository.Tags, query.Tag)) ||
			!fact.matches(query.GitFilter) {
			return false
		}
		return !query.Attention || item.placement().Unapplied || observe(item).Unapplied
	}
	var nodes []projectTreeNode
	if unfiltered {
		// Folding happens after collection. Every indexed item is visited once.
		nodes = make([]projectTreeNode, 0, len(index.items))
	}
	var collect func(string, int)
	collect = func(parent string, depth int) {
		if ctx.Err() != nil {
			return
		}
		children := index.children[parent]
		appendRepositories := func() {
			var repositories []*indexedProject
			for _, item := range children {
				if item.repository == nil || !matches(item) {
					continue
				}
				if query.Sort == "" {
					nodes = append(nodes, projectTreeNode{item: item, depth: depth})
					continue
				}
				if unfiltered && repositories == nil {
					repositories = make([]*indexedProject, 0, len(children))
				}
				repositories = append(repositories, item)
			}
			if query.Sort == "name" || query.Sort == "branch" {
				sortProjectText(repositories, query, facts)
			} else if query.Sort != "" {
				slices.SortStableFunc(repositories, func(a, b *indexedProject) int {
					return compareProjectRepositories(a, b, query, facts, observe)
				})
			}
			for _, item := range repositories {
				nodes = append(nodes, projectTreeNode{item: item, depth: depth})
			}
		}
		if parent != "" {
			appendRepositories()
		}
		for _, item := range children {
			if item.category == nil {
				continue
			}
			at := len(nodes)
			nodes = append(nodes, projectTreeNode{item: item, depth: depth})
			collect(item.category.ID, depth+1)
			if len(nodes) > at+1 {
				nodes[at].hasChildren = true
			} else if !matches(item) {
				nodes = nodes[:at]
			}
		}
		if parent == "" {
			appendRepositories()
		}
	}
	collect("", 0)
	if err := ctx.Err(); err != nil {
		return ProjectTreePage{}, err
	}
	visible := nodes[:0]
	hiddenAfter := -1
	page := max(1, query.Page)
	for _, node := range nodes {
		id := node.item.placement().ID
		closed := node.hasChildren && (query.Collapsed != folded[id])
		result.CanExpand = result.CanExpand || closed
		result.CanCollapse = result.CanCollapse || (node.hasChildren && !closed)
		if hiddenAfter >= 0 && node.depth > hiddenAfter {
			continue
		}
		hiddenAfter = -1
		if closed {
			hiddenAfter = node.depth
		}
		if id == query.Focus {
			page = len(visible)/projectTreePageSize + 1
		}
		visible = append(visible, node)
	}
	result.Total = len(visible)
	result.PageCount = max(1, (result.Total+projectTreePageSize-1)/projectTreePageSize)
	result.Page = min(page, result.PageCount)
	start := (result.Page - 1) * projectTreePageSize
	pageNodes := visible[start:min(start+projectTreePageSize, result.Total)]
	inPage := make(map[string]bool, len(pageNodes))
	for _, node := range pageNodes {
		inPage[node.item.placement().ID] = true
	}
	for _, node := range pageNodes {
		if err := ctx.Err(); err != nil {
			return ProjectTreePage{}, err
		}
		item := node.item
		row := ProjectTreeRow{Depth: node.depth, HasChildren: node.hasChildren}
		if item.category != nil {
			category := *item.category
			category.ProjectPlacement = observe(item)
			row.Kind, row.Category = "category", &category
		} else {
			repository := *item.repository
			repository.ProjectPlacement = observe(item)
			row.Kind, row.Repository = "repo", &repository
		}
		result.Rows = append(result.Rows, row)
		for parent := item.parent(); parent != ""; parent = index.items[parent].parent() {
			if inPage[parent] {
				break
			}
			ancestor := *index.items[parent].category
			ancestor.ProjectPlacement = observe(index.items[parent])
			result.Ancestors = append(result.Ancestors, ancestor)
			inPage[parent] = true
		}
	}
	return result, nil
}

func projectIDSet(ids []string) map[string]bool {
	result := make(map[string]bool, len(ids))
	for _, id := range ids {
		result[id] = true
	}
	return result
}
