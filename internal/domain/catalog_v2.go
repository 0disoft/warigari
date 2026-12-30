package domain

import (
	"bytes"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
)

type ProjectRemote struct {
	Provider string `json:"provider"`
	Project  string `json:"project"`
}

// RepositorySource describes a shared repository; Repository continues to
// describe one placement in the filesystem and restore planners.
type RepositorySource struct {
	ID       string         `json:"id"`
	Origin   *ProjectRemote `json:"origin"`
	Upstream *ProjectRemote `json:"upstream,omitempty"`
}

type catalogV2 struct {
	Format     string             `json:"format"`
	Version    int                `json:"schemaVersion"`
	Sources    []RepositorySource `json:"sources"`
	Workspaces []workspaceV2      `json:"workspaces"`
	Profiles   []RestoreProfile   `json:"restoreProfiles,omitempty"`
}

type workspaceV2 struct {
	ID         string        `json:"id"`
	Name       string        `json:"name"`
	Scan       Scan          `json:"scan"`
	Categories []Category    `json:"categories"`
	Placements []placementV2 `json:"placements"`
}

type placementV2 struct {
	ID            string   `json:"id"`
	SourceID      string   `json:"sourceId"`
	CategoryID    *string  `json:"categoryId"`
	DirectoryName string   `json:"directoryName"`
	Tags          []string `json:"tags,omitempty"`
	Description   string   `json:"description,omitempty"`
}

func RepositorySourceFor(repo Repository) RepositorySource {
	if repo.Source != nil {
		return *repo.Source
	}
	source := RepositorySource{ID: StableID("src", repo.ID)}
	if repo.GitHub != nil {
		source.Origin = &ProjectRemote{Provider: "github", Project: repo.GitHub.Owner + "/" + repo.GitHub.Name}
	}
	return source
}

func GitHubProjection(source RepositorySource) *GitHub {
	if source.Origin == nil || source.Origin.Provider != "github" {
		return nil
	}
	owner, name, _ := strings.Cut(source.Origin.Project, "/")
	return &GitHub{Host: "github.com", Owner: owner, Name: name}
}

// UpgradeCatalog preserves every legacy placement ID. GitLab entries are the
// mappings explicitly selected for sharing, never all device-local mappings.
func UpgradeCatalog(c Catalog, sharedGitLab map[string]string) Catalog {
	out := c.Canonical()
	out.Version = 2
	for i := range out.Workspaces {
		for j := range out.Workspaces[i].Repositories {
			repo := &out.Workspaces[i].Repositories[j]
			source := RepositorySourceFor(*repo)
			if source.Origin == nil && sharedGitLab[repo.ID] != "" {
				source.Origin = &ProjectRemote{Provider: "gitlab", Project: sharedGitLab[repo.ID]}
			}
			repo.Source = &source
		}
	}
	return out
}

type legacyCatalog Catalog

var gitHubProjectV2 = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,37}[A-Za-z0-9])?/[A-Za-z0-9_.-]{1,100}$`)
var gitLabSegment = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,254}$`)

// ValidGitLabPath accepts a GitLab.com namespace and project, including subgroups.
func ValidGitLabPath(project string) bool {
	parts := strings.Split(project, "/")
	if len(parts) < 2 || len(parts) > 21 {
		return false
	}
	for _, part := range parts {
		if !gitLabSegment.MatchString(part) || strings.HasSuffix(part, ".") || strings.Contains(part, "..") {
			return false
		}
	}
	return !strings.HasSuffix(strings.ToLower(parts[len(parts)-1]), ".git")
}

// CanonicalGitLabPath requires the lowercase identity used in stored sources.
func CanonicalGitLabPath(project string) bool {
	return ValidGitLabPath(project) && project == strings.ToLower(project)
}

func validProjectRemote(remote ProjectRemote) bool {
	switch remote.Provider {
	case "github":
		parts := strings.Split(remote.Project, "/")
		return gitHubProjectV2.MatchString(remote.Project) && parts[1] != "." && parts[1] != ".."
	case "gitlab":
		return CanonicalGitLabPath(remote.Project)
	default:
		return false
	}
}

func validateCatalogV2(value any) (any, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	var catalog Catalog
	if err := json.Unmarshal(raw, &catalog); err != nil {
		return nil, err
	}
	if err := validateRestoreProfiles(catalog.Profiles); err != nil {
		return nil, err
	}
	for _, w := range catalog.Workspaces {
		for _, repo := range w.Repositories {
			source := repo.Source
			if (source.Origin != nil && !validProjectRemote(*source.Origin)) ||
				(source.Upstream != nil && (source.Origin == nil || !validProjectRemote(*source.Upstream) || *source.Upstream == *source.Origin)) {
				return nil, errors.New("Repository sources must contain canonical and distinct origin and upstream identities.")
			}
		}
	}
	catalog.Version = 1
	projected, err := Encode(catalog)
	if err != nil {
		return nil, err
	}
	return Parse(projected)
}

func (c Catalog) MarshalJSON() ([]byte, error) {
	var output bytes.Buffer
	encoder := json.NewEncoder(&output)
	encoder.SetEscapeHTML(false)
	var document any = legacyCatalog(c)
	if c.Version == 2 {
		wire := catalogV2{Format: c.Format, Version: 2, Sources: []RepositorySource{}, Workspaces: []workspaceV2{}, Profiles: c.Profiles}
		sources := map[string]RepositorySource{}
		for _, w := range c.Workspaces {
			ws := workspaceV2{ID: w.ID, Name: w.Name, Scan: w.Scan, Categories: w.Categories, Placements: []placementV2{}}
			for _, repo := range w.Repositories {
				source := RepositorySourceFor(repo)
				if previous, found := sources[source.ID]; found && Hash(previous) != Hash(source) {
					return nil, Fail("CATALOG_INVALID", "Placements disagree about their shared repository source.")
				}
				sources[source.ID] = source
				ws.Placements = append(ws.Placements, placementV2{ID: repo.ID, SourceID: source.ID, CategoryID: repo.CategoryID,
					DirectoryName: repo.DirectoryName, Tags: repo.Tags, Description: repo.Description})
			}
			wire.Workspaces = append(wire.Workspaces, ws)
		}
		for _, source := range sources {
			wire.Sources = append(wire.Sources, source)
		}
		slices.SortFunc(wire.Sources, func(a, b RepositorySource) int { return strings.Compare(a.ID, b.ID) })
		document = wire
	}
	if err := encoder.Encode(document); err != nil {
		return nil, err
	}
	return bytes.TrimSuffix(output.Bytes(), []byte("\n")), nil
}

func (c *Catalog) UnmarshalJSON(data []byte) error {
	var version struct {
		Version int `json:"schemaVersion"`
	}
	if err := json.Unmarshal(data, &version); err != nil {
		return err
	}
	if version.Version != 2 {
		var legacy legacyCatalog
		if err := json.Unmarshal(data, &legacy); err != nil {
			return err
		}
		*c = Catalog(legacy)
		return nil
	}
	var wire catalogV2
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	sources := make(map[string]RepositorySource, len(wire.Sources))
	for _, source := range wire.Sources {
		if _, exists := sources[source.ID]; exists {
			return Fail("CATALOG_INVALID", "Repository source IDs must be unique.")
		}
		sources[source.ID] = source
	}
	used := map[string]bool{}
	out := Catalog{Format: wire.Format, Version: 2, Workspaces: []Workspace{}, Profiles: wire.Profiles}
	for _, w := range wire.Workspaces {
		ws := Workspace{ID: w.ID, Name: w.Name, Scan: w.Scan, Categories: w.Categories, Repositories: []Repository{}}
		for _, placement := range w.Placements {
			source, ok := sources[placement.SourceID]
			if !ok {
				return Fail("CATALOG_INVALID", "A checkout placement references a missing repository source.")
			}
			used[source.ID] = true
			ws.Repositories = append(ws.Repositories, Repository{ID: placement.ID, CategoryID: placement.CategoryID, DirectoryName: placement.DirectoryName,
				Tags: placement.Tags, Description: placement.Description, GitHub: GitHubProjection(source), Source: &source})
		}
		out.Workspaces = append(out.Workspaces, ws)
	}
	if len(used) != len(sources) {
		return Fail("CATALOG_INVALID", "The catalog contains an unused repository source.")
	}
	*c = out
	return nil
}
