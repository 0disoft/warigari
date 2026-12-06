package gitclient

import (
	"context"
	"strings"
)

// CheckRemoteRead observes the remote's HEAD with the normal Git transport
// and non-interactive credential settings. An empty remote can be readable.
func (c *Client) CheckRemoteRead(ctx context.Context, directory, remote string) error {
	_, err := c.Git(ctx, directory, "ls-remote", "--symref", "--", remote, "HEAD")
	return err
}

func remoteReadFailure(message string) string {
	switch {
	case strings.Contains(message, "authentication failed"),
		strings.Contains(message, "permission denied (publickey"),
		strings.Contains(message, "could not read username"),
		strings.Contains(message, "could not read password"),
		strings.Contains(message, "requested url returned error: 401"):
		return "AUTH_REQUIRED"
	case strings.Contains(message, "could not resolve"),
		strings.Contains(message, "failed to connect"),
		strings.Contains(message, "connection timed out"),
		strings.Contains(message, "connection refused"),
		strings.Contains(message, "connection reset"),
		strings.Contains(message, "operation timed out"),
		strings.Contains(message, "network is unreachable"):
		return "NETWORK_FAILED"
	default:
		// GitHub and GitLab may hide private repositories behind not-found errors.
		return "GIT_FAILED"
	}
}
