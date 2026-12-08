package gitclient

import (
	"context"
	"strings"
	"warigari/internal/adapters/gitremote"
	"warigari/internal/domain"
)

// CheckoutRoute records the destinations reviewed for a checkout with
// several remotes. Only repository identities and a URL digest are persisted.
type CheckoutRoute struct {
	ReadRemote     string `json:"readRemote"`
	ReadRepository string `json:"readRepository"`
	PushRemote     string `json:"pushRemote,omitempty"`
	PushRepository string `json:"pushRepository,omitempty"`
	PushRef        string `json:"pushRef,omitempty"`
	Evidence       string `json:"evidence"`
}

func (c *Client) ReviewCheckoutRoute(ctx context.Context, directory, verb string, status Status, remotes map[string]string, repository string) (CheckoutRoute, error) {
	var route CheckoutRoute
	if status.Branch == nil || status.Upstream == nil || !strings.HasPrefix(status.MergeRef, "refs/heads/") {
		return route, domain.Fail("GIT_UPSTREAM_MISSING", "Select a branch that tracks a named remote.")
	}
	read, ok := remotes[status.Remote]
	if !ok {
		return route, domain.Fail("BINDING_AMBIGUOUS", "The tracking remote must be a reviewed GitHub or GitLab remote.")
	}
	readDigest, err := c.detectRemoteURL(ctx, directory, status.Remote, false, read)
	if err != nil {
		return route, err
	}
	route.ReadRemote, route.ReadRepository = status.Remote, read
	route.Evidence = readDigest
	if verb != "push" {
		return route, nil
	}
	pushRemote := status.Remote
	for _, key := range []string{"branch." + *status.Branch + ".pushRemote", "remote.pushDefault"} {
		value, err := c.Git(ctx, directory, "config", "--default", "", "--get", key)
		if err != nil {
			return route, err
		}
		if string(value) != "" {
			pushRemote = string(value)
			break
		}
	}
	if _, exists := remotes[pushRemote]; !exists {
		return route, domain.Fail("BINDING_AMBIGUOUS", "Select a named GitHub or GitLab push remote in Git configuration.")
	}
	pushDigest, err := c.detectRemoteURL(ctx, directory, pushRemote, true, repository)
	if err != nil {
		return route, err
	}
	route.PushRemote, route.PushRepository, route.PushRef = pushRemote, repository, status.MergeRef
	if route.PushRemote != route.ReadRemote || route.PushRepository != route.ReadRepository {
		route.PushRef = "refs/heads/" + *status.Branch
	}
	route.Evidence = domain.Hash([]string{readDigest, pushDigest})
	return route, nil
}

func (c *Client) detectRemoteURL(ctx context.Context, directory, name string, push bool, expected string) (string, error) {
	if expected == "" || !gitremote.Named(name) {
		return "", domain.Fail("BINDING_AMBIGUOUS", "Select a named remote matching the approved repository.")
	}
	args := []string{"remote", "get-url", "--all"}
	if push {
		args = append(args, "--push")
	}
	raw, err := c.Git(ctx, directory, append(args, "--", name)...)
	if err != nil {
		return "", err
	}
	address := string(raw)
	if strings.ContainsAny(address, "\r\n") ||
		gitremote.Key(gitremote.GitHubIdentity(address), gitremote.GitLabIdentity(address)) != expected {
		if push {
			return "", domain.Fail("BINDING_AMBIGUOUS", "The effective push URL must select exactly the registered repository. Check the branch push remote and Git URL rewrites.")
		}
		return "", domain.Fail("BINDING_AMBIGUOUS", "The effective fetch URL must select exactly the reviewed repository.")
	}
	return domain.Digest(raw), nil
}
