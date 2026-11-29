package gitclient

import (
	"context"
	"encoding/json"
	"strings"
	"warigari/internal/domain"
)

func (c *Client) PrivateRepository(ctx context.Context, repository domain.GitHub) (RemoteRepository, error) {
	if repository.Host != "github.com" || !LoginName.MatchString(repository.Owner) || !RepoName.MatchString(repository.Name) || repository.Name == "." || repository.Name == ".." {
		return RemoteRepository{}, domain.Fail("INVALID_ARGUMENT", "Select a canonical github.com repository.")
	}
	raw, e := c.Run(ctx, "gh", "", "repo", "view", repository.Owner+"/"+repository.Name, "--json", "nameWithOwner,isPrivate,viewerPermission")
	if e != nil {
		return RemoteRepository{}, e
	}
	var result RemoteRepository
	if json.Unmarshal(raw, &result) != nil || !strings.EqualFold(result.Name, repository.Owner+"/"+repository.Name) {
		return result, domain.Fail("ACCESS_DENIED", "GitHub did not confirm the selected repository identity.")
	}
	if !result.Private {
		return result, domain.Fail("SYNC_NOT_PRIVATE", "Catalog synchronization requires a private repository.")
	}
	return result, nil
}

// CatalogGit operates only in Warigari's owned bare object cache. It never checks out remote files.
func (c *Client) CatalogGit(ctx context.Context, directory string, args ...string) ([]byte, error) {
	prefix := []string{"-c", "core.hooksPath=", "-c", "core.fsmonitor=false", "-c", "core.untrackedCache=false", "-c", "core.attributesFile=", "-c", "commit.gpgSign=false", "-c", "user.name=Warigari", "-c", "user.email=warigari@users.noreply.github.com"}
	return c.Git(ctx, directory, append(prefix, args...)...)
}
