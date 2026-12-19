package gitclient

import (
	"context"
	"regexp"
	"strconv"
	"strings"
)

// CommitDistance counts commits reachable from only one side of a saved pin.
// Unknown history must not look like an exact match or zero outgoing work.
type CommitDistance struct {
	Relation  string `json:"relation"`
	LocalOnly *int   `json:"localOnly,omitempty"`
	SavedOnly *int   `json:"savedOnly,omitempty"`
}

var fullCommitID = regexp.MustCompile("^(?:[0-9a-f]{40}|[0-9a-f]{64})$")

func (c *Client) CompareLocalCommits(ctx context.Context, directory, local, saved string) CommitDistance {
	unknown := CommitDistance{Relation: "unknown"}
	if !fullCommitID.MatchString(local) || !fullCommitID.MatchString(saved) || len(local) != len(saved) {
		return unknown
	}
	left, right := 0, 0
	result := CommitDistance{Relation: "same", LocalOnly: &left, SavedOnly: &right}
	if local == saved {
		return result
	}
	ctx = context.WithValue(ctx, localStatusContextKey{}, true)
	shallow, err := c.Git(ctx, directory, "rev-parse", "--is-shallow-repository")
	if err != nil || string(shallow) != "false" {
		return unknown
	}
	raw, err := c.Git(ctx, directory, "--no-replace-objects", "rev-list", "--left-right", "--count", local+"..."+saved, "--")
	fields := strings.Fields(string(raw))
	if err != nil || len(fields) != 2 {
		return unknown
	}
	left, err = strconv.Atoi(fields[0])
	if err != nil || left < 0 {
		return unknown
	}
	right, err = strconv.Atoi(fields[1])
	if err != nil || right < 0 {
		return unknown
	}
	switch {
	case left > 0 && right > 0:
		result.Relation = "diverged"
	case left > 0:
		result.Relation = "ahead"
	case right > 0:
		result.Relation = "behind"
	default:
		return unknown
	}
	return result
}
