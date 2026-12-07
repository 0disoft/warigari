package storage

import (
	"io"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"

	"warigari/internal/adapters/fileops"
	"warigari/internal/adapters/gitremote"
	"warigari/internal/domain"
)

const ReposDocumentLimit = 48 * 1024

type reposDocument struct {
	Repositories map[string]reposGitEntry `yaml:"repositories"`
}

type reposGitEntry struct {
	Type    string `yaml:"type"`
	URL     string `yaml:"url"`
	Version string `yaml:"version,omitempty"`
}

func parseRepos(input string) ([]RestorePin, error) {
	invalid := domain.Fail("SCHEMA_INVALID", "Use a single .repos mapping of portable paths with Git type, URL, and an optional version.")
	if !utf8.ValidString(input) || len(input) > ReposDocumentLimit {
		return nil, invalid
	}
	reader := yaml.NewDecoder(strings.NewReader(input))
	var doc yaml.Node
	if err := reader.Decode(&doc); err != nil || doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 {
		return nil, invalid
	}
	var extra yaml.Node
	if err := reader.Decode(&extra); err != io.EOF {
		return nil, invalid
	}
	root, valid := reposFields(doc.Content[0])
	if !valid || len(root) != 1 || root["repositories"] == nil {
		return nil, invalid
	}
	entries, valid := reposFields(root["repositories"])
	if !valid || len(entries) == 0 || len(entries) > gitPlanTargetLimit {
		return nil, invalid
	}

	result := make([]RestorePin, 0, len(entries))
	seen := map[string]bool{}
	keys := make([]string, 0, len(entries))
	for key := range entries {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range keys {
		folded := domain.Fold(key)
		if len(key) > 4096 || fileops.Relative(key, false) != nil || seen[folded] {
			return nil, domain.Fail("PATH_INVALID", "Use distinct portable relative repository paths in the .repos file.")
		}
		for part := range strings.SplitSeq(key, "/") {
			if err := domain.PortableName(part); err != nil {
				return nil, err
			}
		}
		for _, prior := range result {
			if strings.HasPrefix(folded, domain.Fold(prior.Path)+"/") || strings.HasPrefix(domain.Fold(prior.Path), folded+"/") {
				return nil, domain.Fail("PATH_CONFLICT", "A repository path cannot contain another repository in the same .repos file.")
			}
		}
		seen[folded] = true
		fields, valid := reposFields(entries[key])
		if !valid {
			return nil, invalid
		}
		entry := RestorePin{Path: key}
		for name, node := range fields {
			if node.Kind != yaml.ScalarNode || node.Anchor != "" || node.Style&yaml.TaggedStyle != 0 {
				return nil, invalid
			}
			switch name {
			case "type":
				if node.Tag != "!!str" || node.Value != "git" {
					return nil, domain.Fail("GIT_STRUCTURE_UNSUPPORTED", "Only Git entries are supported in a .repos file.")
				}
			case "url":
				if node.Tag != "!!str" {
					return nil, invalid
				}
				entry.Remote, entry.Transport = reposRemote(node.Value)
			case "version":
				if node.Tag == "!!null" {
					continue
				}
				if node.Value != "" && !validRestoreRevision(node.Value) {
					return nil, invalid
				}
				entry.Revision = node.Value
			default:
				return nil, invalid
			}
		}
		if fields["type"] == nil || fields["url"] == nil {
			return nil, invalid
		}
		if entry.Remote == "" {
			return nil, domain.Fail("GIT_STRUCTURE_UNSUPPORTED", "Use credential-free GitHub.com or GitLab.com HTTPS or Git SSH URLs.")
		}
		result = append(result, entry)
	}
	return result, nil
}

func reposFields(node *yaml.Node) (map[string]*yaml.Node, bool) {
	if node.Kind != yaml.MappingNode || node.Anchor != "" || node.Tag != "!!map" || node.Style&yaml.TaggedStyle != 0 {
		return nil, false
	}
	result := make(map[string]*yaml.Node, len(node.Content)/2)
	for i := 0; i < len(node.Content); i += 2 {
		key := node.Content[i]
		if key.Kind != yaml.ScalarNode || key.Tag != "!!str" || key.Anchor != "" || key.Style&yaml.TaggedStyle != 0 || result[key.Value] != nil {
			return nil, false
		}
		result[key.Value] = node.Content[i+1]
	}
	return result, true
}

func reposRemote(raw string) (identity, transport string) {
	if strings.HasPrefix(raw, "git@github.com:") || strings.HasPrefix(raw, "git@gitlab.com:") {
		return gitremote.Key(gitremote.GitHubIdentity(raw), gitremote.GitLabIdentity(raw)), "ssh"
	}
	parsed, err := url.Parse(raw)
	if err != nil || parsed.Host == "" || parsed.RawQuery != "" || parsed.ForceQuery || parsed.Fragment != "" || parsed.RawPath != "" || parsed.Opaque != "" {
		return "", ""
	}
	switch parsed.Scheme {
	case "https":
		if parsed.User != nil || parsed.Port() != "" {
			return "", ""
		}
	case "ssh":
		if parsed.User == nil || parsed.User.String() != "git" || (parsed.Port() != "" && parsed.Port() != "22") {
			return "", ""
		}
	default:
		return "", ""
	}
	return gitremote.Key(gitremote.GitHubIdentity(raw), gitremote.GitLabIdentity(raw)), parsed.Scheme
}

func encodeRepos(manifest RestoreManifest) (string, error) {
	document := reposDocument{Repositories: make(map[string]reposGitEntry, len(manifest.Entries))}
	for _, entry := range manifest.Entries {
		github, gitlab := restoreRemoteParts(entry.Remote)
		document.Repositories[entry.Path] = reposGitEntry{Type: "git", URL: gitremote.CloneURL(github, gitlab, entry.Transport), Version: entry.Revision}
	}
	data, err := yaml.Marshal(document)
	return string(data), err
}

func restoreRemoteParts(remote string) (*domain.GitHub, string) {
	if project, ok := strings.CutPrefix(remote, "gitlab.com/"); ok {
		return nil, project
	}
	return gitremote.GitHubIdentity("https://" + remote), ""
}
