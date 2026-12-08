package discovery

import (
	"context"
	"os"
	"path"
	"strings"
	"time"

	"warigari/internal/domain"
)

// PreferredRestoreCheckouts observes only the named paths and their ancestors.
// A missing result provides no evidence about the rest of the workspace.
func PreferredRestoreCheckouts(ctx context.Context, root *os.Root, workspace domain.Workspace, local domain.LocalWorkspace,
	preferred []string, cache *GitConfigCache) ([]Candidate, int, error) {
	ctx, cancel := context.WithTimeout(ctx, time.Duration(DefaultLimits.Seconds)*time.Second)
	defer cancel()
	policy, err := PolicyFor(root, workspace.Scan, Options{})
	if err != nil {
		return nil, 0, err
	}
	rules := compileRules(policy)
	rootEntry, err := observe(ctx, root, ".", cache, true)
	if err != nil {
		return nil, 0, err
	}
	if rootEntry.Kind == "repository" {
		return nil, 0, domain.Fail("SCAN_ROOT_IS_REPOSITORY", "The workspace root is itself a Git repository. Choose its parent or a different workspace root.")
	}
	bound := make(map[string]bool, len(local.Bindings))
	for _, binding := range local.Bindings {
		bound[domain.Fold(binding.ActualPath)] = true
	}
	observed := map[string]Candidate{}
	matches := []Candidate{}
	seen := map[string]bool{}
	visited := 0
	for _, relative := range preferred {
		if ctx.Err() != nil || visited >= DefaultLimits.Entries {
			break
		}
		if seen[relative] || bound[domain.Fold(relative)] || relative == "." || path.Clean(relative) != relative {
			continue
		}
		seen[relative] = true
		parts := strings.Split(relative, "/")
		if len(parts) > DefaultLimits.Depth {
			continue
		}
		current := ""
		for i, part := range parts {
			current = path.Join(current, part)
			if domain.PortableName(part) != nil || excluded(policy, rules, current) || ctx.Err() != nil {
				break
			}
			entry, seen := observed[current]
			if !seen {
				if visited >= DefaultLimits.Entries {
					break
				}
				visited++
				next, err := observe(ctx, root, current, cache, true)
				if err == nil {
					entry = next
				}
				observed[current] = entry
			}
			if i == len(parts)-1 && entry.Kind == "repository" {
				matches = append(matches, entry)
			}
			if entry.Kind != "category" {
				break
			}
		}
	}
	return matches, visited, nil
}
