package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"warigari/internal/adapters/fileops"
	"warigari/internal/adapters/gitclient"
	"warigari/internal/domain"
)

func TestProjectTreePageBoundsPlacementChecks(t *testing.T) {
	revision, recorded := "catalog", "identity"
	workspace := domain.Workspace{ID: "workspace", Categories: []domain.Category{{ID: "group", Name: "Group"}}}
	local := domain.LocalWorkspace{Root: t.TempDir(), TargetRevision: &revision}
	parent := workspace.Categories[0].ID
	local.Bindings = append(local.Bindings, projectTestBinding(parent, "category", "Group", &revision, &recorded))
	for i := range 999 {
		id, name := fmt.Sprintf("repo-%04d", i), fmt.Sprintf("project-%04d", i)
		workspace.Repositories = append(workspace.Repositories, domain.Repository{ID: id, DirectoryName: name, CategoryID: &parent})
		local.Bindings = append(local.Bindings, projectTestBinding(id, "repository", "Group/"+name, &revision, &recorded))
	}
	index := indexProjectTree(&workspace, &local)
	verifyCount := 0
	verify := func(root *os.Root, binding *domain.Binding) bool {
		if root == nil || binding == nil {
			t.Fatal("live verification must have a root and recorded binding")
		}
		verifyCount++
		return binding.EntityID != "repo-0000"
	}
	read := func(query ProjectTreeQuery) ProjectTreePage {
		t.Helper()
		verifyCount = 0
		page, err := index.page(t.Context(), query, nil, verify)
		if err != nil {
			t.Fatal(err)
		}
		return page
	}
	first := read(ProjectTreeQuery{})
	if first.Total != 1000 || len(first.Rows) != 40 || verifyCount != 40 || !first.Rows[1].Repository.Unapplied {
		t.Fatalf("unexpected first page: total=%d rows=%d checks=%d", first.Total, len(first.Rows), verifyCount)
	}
	deep := read(ProjectTreeQuery{Page: 25, Selected: []string{"repo-0000", "missing"}})
	if len(deep.Rows) != 40 || len(deep.Ancestors) != 1 || verifyCount != 41 ||
		!slices.Equal(deep.Selected, []string{"repo-0000"}) || !slices.Equal(deep.SelectedLinked, deep.Selected) {
		t.Fatalf("unexpected deep page: page=%d rows=%d ancestors=%d checks=%d", deep.Page, len(deep.Rows), len(deep.Ancestors), verifyCount)
	}
	search := read(ProjectTreeQuery{Search: "PROJECT-0998"})
	if search.Total != 2 || search.Rows[1].Repository.ID != "repo-0998" || verifyCount != 2 {
		t.Fatalf("unexpected search results: %+v (%d checks)", search, verifyCount)
	}
	collapsed := read(ProjectTreeQuery{Collapsed: true})
	if collapsed.Total != 1 || verifyCount != 1 || !collapsed.CanExpand || collapsed.CanCollapse {
		t.Fatalf("unexpected collapsed results: %+v (%d checks)", collapsed, verifyCount)
	}
	focused := read(ProjectTreeQuery{Focus: "repo-0998", Collapsed: true})
	if focused.Page != 25 || !slices.Equal(focused.FocusParents, []string{parent}) ||
		focused.Rows[len(focused.Rows)-1].Repository.ID != "repo-0998" {
		t.Fatalf("focus did not open the required path: page=%d parents=%v", focused.Page, focused.FocusParents)
	}
	attention := read(ProjectTreeQuery{Attention: true, Search: "PROJECT-0000"})
	if attention.Total != 2 || verifyCount != 2 || !attention.Rows[1].Repository.Unapplied {
		t.Fatalf("attention omitted the replaced path: %+v (%d checks)", attention, verifyCount)
	}
}

func TestProjectTreeChecksLiveBindingsAndUsesObservedGit(t *testing.T) {
	store, root, workspace, id := gitWorkspace(t)
	read := func(query ProjectTreeQuery) ProjectTreePage {
		t.Helper()
		result, err := store.ProjectTree(t.Context(), workspace, query)
		if err != nil {
			t.Fatal(err)
		}
		return result.(ProjectTreePage)
	}
	data, err := store.GitStatus(t.Context(), workspace, []string{id}, false, false)
	if err != nil {
		t.Fatal(err)
	}
	status := data["repositories"].([]gitclient.Status)[0]
	if status.Branch == nil {
		t.Fatalf("fixture has no observed branch: %+v", status)
	}
	value := read(ProjectTreeQuery{Search: *status.Branch, Selected: []string{id}})
	if len(value.Rows) != 1 || !value.Rows[0].Repository.IdentityVerified || value.Rows[0].Repository.ID != id {
		t.Fatalf("expected cached branch search result: %+v", value)
	}
	relative := value.Rows[0].Repository.DesiredPath
	original := filepath.Join(root, relative)
	if err := os.Rename(original, filepath.Join(root, "old-checkout")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(original, 0700); err != nil {
		t.Fatal(err)
	}
	after := read(ProjectTreeQuery{Attention: true})
	if len(after.Rows) != 1 || !after.Rows[0].Repository.Unapplied || after.Rows[0].Repository.IdentityVerified {
		t.Fatalf("page still trusts the replaced directory: %+v", after)
	}
}

func projectTestBinding(id, kind, path string, revision, identity *string) domain.Binding {
	return domain.Binding{EntityID: id, Kind: kind, ActualPath: path, AppliedRevision: revision, DirectoryIdentity: identity}
}

// Both reads include snapshot loading and JSON encoding. The fixture uses real
// recorded directory identities to measure the first page on the same device.
func BenchmarkProjectTreeFirstPage(b *testing.B) {
	store, root, workspace := registeredFixture(b)
	ctx := context.Background()
	workspaceRoot, err := os.OpenRoot(root)
	if err != nil {
		b.Fatal(err)
	}
	defer workspaceRoot.Close()
	err = store.locked(ctx, true, func(data *os.Root) error {
		base, err := store.load(data, true)
		if err != nil {
			return err
		}
		target := domain.Clone(base.Snapshot)
		w, local := target.Find(workspace)
		for i := range 1000 {
			id, name := domain.ID("repo"), fmt.Sprintf("project-%04d", i)
			if err := workspaceRoot.Mkdir(name, 0700); err != nil {
				return err
			}
			native, err := fileops.ID(workspaceRoot, name)
			if err != nil {
				return err
			}
			identity := domain.Digest([]byte(native))
			w.Repositories = append(w.Repositories, domain.Repository{ID: id, DirectoryName: name})
			local.Bindings = append(local.Bindings, projectTestBinding(id, "repository", name, local.TargetRevision, &identity))
		}
		return store.commit(data, base, target)
	})
	if err != nil {
		b.Fatal(err)
	}
	for _, probe := range []struct {
		name string
		read func() (any, error)
	}{
		{"legacy", func() (any, error) { return store.Catalog(ctx, workspace) }},
		{"paged", func() (any, error) { return store.ProjectTree(ctx, workspace, ProjectTreeQuery{}) }},
	} {
		b.Run(probe.name, func(b *testing.B) {
			if _, err := probe.read(); err != nil {
				b.Fatal(err)
			}
			samples := make([]time.Duration, b.N)
			var payload []byte
			b.ResetTimer()
			for i := range b.N {
				start := time.Now()
				result, err := probe.read()
				if err != nil {
					b.Fatal(err)
				}
				payload, err = json.Marshal(result)
				if err != nil {
					b.Fatal(err)
				}
				samples[i] = time.Since(start)
			}
			b.StopTimer()
			slices.Sort(samples)
			b.ReportMetric(float64(samples[(len(samples)-1)*95/100].Nanoseconds()), "p95-ns/op")
			b.ReportMetric(float64(len(payload)), "response-bytes")
		})
	}
}

func TestTreeIndexBoundedByWorkspaceAndRevision(t *testing.T) {
	var cache projectTreeCache
	digest := "a"
	view := View{Digest: &digest}
	get := func(id string) *projectTreeIndex {
		return cache.describe(view, &domain.Workspace{ID: id}, &domain.LocalWorkspace{})
	}
	a := get("a")
	b := get("b")
	if a == b || get("a") != a {
		t.Fatal("expected cross-workspace reuse")
	}
	get("c")
	get("d")
	get("e")
	if len(cache.indexes) != 4 || get("a") == a {
		t.Fatal("expected bounded eviction")
	}
	digest = "b"
	if get("b") == b || len(cache.indexes) != 1 {
		t.Fatal("stale revision")
	}
}

func BenchmarkProjectTreeSortPage(b *testing.B) {
	const size = 2000
	workspace := domain.Workspace{ID: "workspace"}
	local := domain.LocalWorkspace{Root: b.TempDir()}
	facts := make(map[string]projectGitFact, size)
	for i := range size {
		id := fmt.Sprintf("repo-%04d", i)
		name := fmt.Sprintf("Project-%04d", i*787%size)
		workspace.Repositories = append(workspace.Repositories, domain.Repository{ID: id, DirectoryName: name})
		facts[id] = projectGitFact{branch: fmt.Sprintf("feature/Issue-%04d", i*983%size)}
	}
	index := indexProjectTree(&workspace, &local)
	for _, column := range []string{"name", "branch", "unsorted"} {
		b.Run(column, func(b *testing.B) {
			query := ProjectTreeQuery{}
			var observed map[string]projectGitFact
			if column != "unsorted" {
				query.Sort = column
			}
			if column == "branch" {
				observed = facts
			}
			b.ReportAllocs()
			for b.Loop() {
				page, err := index.page(b.Context(), query, observed, placementIdentityVerified)
				if err != nil || page.Total != size || len(page.Rows) != projectTreePageSize {
					b.Fatalf("incomplete page: %d, %v", page.Total, err)
				}
			}
		})
	}
}

func TestProjectTreeTextSortPreservesTiesAndIndex(t *testing.T) {
	w := domain.Workspace{Repositories: []domain.Repository{
		{ID: "a", DirectoryName: "Zulu"}, {ID: "b", DirectoryName: "alpha"}, {ID: "c", DirectoryName: "Beta"}, {ID: "d", DirectoryName: "omega"},
	}}
	index := indexProjectTree(&w, &domain.LocalWorkspace{Root: t.TempDir()})
	facts := map[string]projectGitFact{"a": {branch: "Feature"}, "c": {branch: "feature"}, "d": {branch: "Main"}}
	for _, tc := range []struct {
		column string
		desc   bool
		want   string
	}{
		{"name", false, "bcda"}, {"name", true, "adcb"},
		{"branch", false, "bacd"}, {"branch", true, "dacb"}, {"", false, "abcd"},
	} {
		page, err := index.page(t.Context(), ProjectTreeQuery{Sort: tc.column, Descending: tc.desc}, facts, placementIdentityVerified)
		if err != nil {
			t.Fatal(err)
		}
		var got string
		for _, row := range page.Rows {
			got += row.Repository.ID
		}
		if got != tc.want {
			t.Fatalf("%s descending=%v: got %s, want %s", tc.column, tc.desc, got, tc.want)
		}
	}
}

func BenchmarkProjectGitFacts(b *testing.B) {
	store, _ := fixtureStore(b)
	const size = 500
	branch, upstream := "main", "origin/main"
	count := 1
	status := gitclient.Status{APIVersion: 1, State: "stale", Branch: &branch, Upstream: &upstream, Incoming: &count, Outgoing: &count, ObservedAt: "2026-01-01T00:00:00Z"}
	if err := store.locked(b.Context(), true, func(root *os.Root) error {
		for range size {
			status.RepositoryID = domain.ID("repo")
			if err := store.writeGitStatus(root, status, status.RepositoryID); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		b.Fatal(err)
	}
	for _, mode := range []string{"cold", "oneChanged"} {
		b.Run(mode, func(b *testing.B) {
			if _, err := store.readProjectGitFacts(b.Context()); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				b.StopTimer()
				if mode == "cold" {
					store.projectFacts.facts = nil
				} else {
					status.Dirty = !status.Dirty
					if err := store.locked(b.Context(), true, func(root *os.Root) error {
						return store.writeGitStatus(root, status, status.RepositoryID)
					}); err != nil {
						b.Fatal(err)
					}
				}
				store.projectFacts.checked = time.Time{}
				b.StartTimer()
				facts, err := store.readProjectGitFacts(b.Context())
				if err != nil || len(facts) != size || facts[status.RepositoryID].dirty != status.Dirty {
					b.Fatalf("incorrect observations: %d, %v", len(facts), err)
				}
			}
		})
	}
}

func TestProjectGitFactsRefreshByContent(t *testing.T) {
	store, _ := fixtureStore(t)
	id := domain.ID("repo")
	branch := "main"
	status := gitclient.Status{APIVersion: 1, RepositoryID: id, State: "stale", Branch: &branch, ObservedAt: "2026-01-01T00:00:00Z"}
	save := func() {
		t.Helper()
		if err := store.locked(t.Context(), true, func(root *os.Root) error { return store.writeGitStatus(root, status, "checkout") }); err != nil {
			t.Fatal(err)
		}
	}
	read := func() map[string]indexedProjectGitFact {
		t.Helper()
		store.projectFacts.checked = time.Time{}
		facts, err := store.readProjectGitFacts(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return facts
	}
	save()
	original := read()
	if original[id].branch != "main" || read()[id].branch != "main" {
		t.Fatal("missing original observation")
	}
	branch = "test"
	save()
	if read()[id].branch != "test" || original[id].branch != "main" {
		t.Fatal("same-length replacement lost or previous snapshot mutated")
	}
	file := filepath.Join(store.Directory, "git-status", id+".json")
	status.State = "invalid"
	raw, err := domain.Encode(gitCache{"warigari.git-cache", 1, "checkout", status})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if len(read()) != 0 {
		t.Fatal("invalid replacement retained a fact")
	}
	status.State = "stale"
	save()
	if read()[id].branch != "test" {
		t.Fatal("repaired observation missing")
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	if len(read()) != 0 {
		t.Fatal("deleted observation retained")
	}
}

func TestProjectTreeOrderAcrossFilteredAndUnfilteredPages(t *testing.T) {
	parent := "group"
	workspace := domain.Workspace{
		Categories: []domain.Category{{ID: parent, Name: "Group"}, {ID: "child", ParentID: &parent, Name: "Child"}},
		Repositories: []domain.Repository{
			{ID: "root", DirectoryName: "Alpha"},
			{ID: "z", DirectoryName: "Zulu", CategoryID: &parent},
			{ID: "a", DirectoryName: "Alpha", CategoryID: &parent, Tags: []string{"web"}},
		},
	}
	index := indexProjectTree(&workspace, &domain.LocalWorkspace{Root: t.TempDir()})
	for _, tc := range []struct {
		query ProjectTreeQuery
		want  string
	}{
		{ProjectTreeQuery{}, "group z a child root"},
		{ProjectTreeQuery{Sort: "name"}, "group a z child root"},
		{ProjectTreeQuery{Archived: []string{"z"}}, "group a child root"},
		{ProjectTreeQuery{Tag: "web"}, "group a"},
		{ProjectTreeQuery{Search: "alpha"}, "group a root"},
		{ProjectTreeQuery{Collapsed: true}, "group root"},
		{ProjectTreeQuery{}, "group z a child root"},
	} {
		page, err := index.page(t.Context(), tc.query, nil, placementIdentityVerified)
		if err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, row := range page.Rows {
			if row.Category != nil {
				ids = append(ids, row.Category.ID)
			} else {
				ids = append(ids, row.Repository.ID)
			}
		}
		if got := strings.Join(ids, " "); got != tc.want {
			t.Fatalf("query %+v: got %q, want %q", tc.query, got, tc.want)
		}
	}
}
