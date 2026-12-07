package discovery

import (
	"context"
	"os/exec"
	"sort"
	"strings"
	"sync"

	"warigari/internal/adapters/gitremote"
	"warigari/internal/domain"
)

// GitConfigCache retains bounded, credential-free classification of exact Git
// config bytes for read-only restore reviews. Directory and HEAD evidence is
// always checked afresh. Mutation paths use uncached observations.
type GitConfigCache struct {
	mu      sync.Mutex
	entries map[string]gitConfiguration
}

type gitConfiguration struct {
	structure     string
	github        *domain.GitHub
	gitlab        string
	remotes       []GitHubRemote
	code, message string
	blocked       bool
}

const gitConfigCacheLimit = 2048

func (cache *GitConfigCache) classify(ctx context.Context, digest string, data []byte) (gitConfiguration, error) {
	executable, err := exec.LookPath("git")
	if err != nil {
		return gitConfiguration{}, domain.Fail("DEPENDENCY_MISSING", "Git is required to inspect repository configuration.")
	}
	if cache == nil {
		return classifyGitConfig(ctx, executable, data)
	}
	if ctx.Err() != nil {
		return gitConfiguration{}, domain.Fail("GIT_FAILED", "Git configuration could not be inspected within its limits.")
	}
	key := executable + "|" + digest
	cache.mu.Lock()
	cached, exists := cache.entries[key]
	cache.mu.Unlock()
	if exists {
		return cached, nil
	}
	config, err := classifyGitConfig(ctx, executable, data)
	if err != nil {
		return config, err
	}
	cache.mu.Lock()
	defer cache.mu.Unlock()
	if cache.entries == nil || len(cache.entries) >= gitConfigCacheLimit {
		cache.entries = make(map[string]gitConfiguration)
	}
	cache.entries[key] = config
	return config, nil
}

func classifyGitConfig(ctx context.Context, executable string, data []byte) (gitConfiguration, error) {
	values, err := configValues(ctx, executable, data)
	if err != nil {
		return gitConfiguration{}, err
	}
	for key, values := range values {
		if strings.HasPrefix(key, "include") || key == "core.worktree" || strings.HasPrefix(key, "extensions.") || (key == "core.bare" && len(values) > 0 && values[0] != "false") {
			return gitConfiguration{structure: "special-config", code: "GIT_STRUCTURE_UNSUPPORTED",
				message: "Configuration includes, extensions, or custom working trees require explicit inspection.", blocked: true}, nil
		}
	}
	identities := map[string]*domain.GitHub{}
	gitLabProjects := map[string]bool{}
	unsupported := false
	remoteCount := 0
	remotes := []GitHubRemote{}
	for key, urls := range values {
		if strings.HasPrefix(key, "remote.") && strings.HasSuffix(key, ".url") {
			name := strings.TrimSuffix(strings.TrimPrefix(key, "remote."), ".url")
			for _, remote := range urls {
				remoteCount++
				identity := GitHubIdentity(remote)
				if identity != nil {
					identities[gitremote.Key(identity, "")] = identity
					if len(urls) == 1 && gitremote.Named(name) {
						remotes = append(remotes, GitHubRemote{Name: name, Repository: *identity})
					}
				} else if project := gitremote.GitLabIdentity(remote); project != "" {
					gitLabProjects[project] = true
				} else {
					unsupported = true
				}
			}
		}
	}
	config := gitConfiguration{structure: "local-only"}
	if len(identities) == 1 && len(gitLabProjects) == 0 && !unsupported {
		for _, identity := range identities {
			config.github = identity
		}
		config.structure = "github"
	}
	if len(identities) > 1 || (len(identities) > 0 && (unsupported || len(gitLabProjects) > 0)) {
		config.structure = "ambiguous-remotes"
		config.code, config.message, config.blocked = "BINDING_AMBIGUOUS", "Multiple remote identities require an explicit remote choice.", true
		if remoteCount == len(remotes) && len(remotes) <= 32 {
			sort.Slice(remotes, func(i, j int) bool { return remotes[i].Name < remotes[j].Name })
			config.remotes = remotes
		}
	}
	if len(identities) == 0 && len(gitLabProjects) == 1 && !unsupported {
		for project := range gitLabProjects {
			config.gitlab = project
		}
	}
	if remoteCount > 0 && len(identities) == 0 {
		config.structure = "unsupported-remote"
		config.code, config.message = "GIT_STRUCTURE_UNSUPPORTED", "No supported GitHub identity was found. Registration keeps this repository local-only."
	}
	return config, nil
}
