package fileops

import (
	"errors"
	"os"
	"path"
	"path/filepath"
)

type GitMarkerKind uint8

const (
	NoGitMarker GitMarkerKind = iota
	GitOperationMarker
	GitLayoutMarker
)

// FirstGitMarker checks known work-in-progress markers before special layouts.
// On a read error, the kind identifies which group could not be inspected.
func FirstGitMarker(root *os.Root, repository string) (GitMarkerKind, error) {
	for _, group := range []struct {
		kind  GitMarkerKind
		names []string
	}{
		{GitOperationMarker, []string{"index.lock", "HEAD.lock", "config.lock", "packed-refs.lock", "shallow.lock", "MERGE_HEAD", "CHERRY_PICK_HEAD", "REVERT_HEAD", "rebase-merge", "rebase-apply", "sequencer"}},
		{GitLayoutMarker, []string{"worktrees", "modules", "commondir", "objects/info/alternates"}},
	} {
		for _, name := range group.names {
			_, err := root.Lstat(filepath.FromSlash(path.Join(repository, ".git", name)))
			if err == nil || !errors.Is(err, os.ErrNotExist) {
				return group.kind, err
			}
		}
	}
	return NoGitMarker, nil
}
