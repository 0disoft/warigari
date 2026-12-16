package storage

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"github.com/gofrs/flock"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"warigari/internal/domain"
)

var gitOperationPattern = regexp.MustCompile(`^op_[0-9a-f-]{36}$`)

func (s *Store) batchLock(id string) *flock.Flock {
	return flock.New(filepath.Join(s.Directory, "git-operations", id+".lock"), flock.SetPermissions(0600))
}

type gitJournalEvidence struct {
	stamp  string
	digest [32]byte
}

func (s *Store) readGitBatch(root *os.Root, id string) (GitBatch, error) {
	var current GitBatch
	missing := domain.Fail("RESOURCE_NOT_FOUND", "The Git operation was not found.")
	if root == nil {
		return current, missing
	}
	entries, err := list(root, "git-operations")
	if errors.Is(err, os.ErrNotExist) {
		return current, missing
	}
	if err != nil {
		return current, err
	}
	s.gitValidationMu.Lock()
	defer s.gitValidationMu.Unlock()
	validated := make(map[string]gitJournalEvidence, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if !operationFile.MatchString(name) {
			continue
		}
		operationID := strings.TrimSuffix(name, ".json")
		relative := "git-operations/" + name
		previous, known := s.gitValidated[operationID]
		var evidence gitJournalEvidence
		if operationID != id {
			info, err := entry.Info()
			if err != nil {
				return GitBatch{}, err
			}
			if info.Mode().IsRegular() && info.Size() <= domain.MaxDocumentBytes {
				evidence.stamp = historyJournalStamp(root, relative, info)
			}
			// The stamp includes native identity and change time. If unavailable,
			// keep checking the historical file's bytes on every checkpoint.
			if known && evidence.stamp != "" && evidence.stamp == previous.stamp {
				validated[operationID] = previous
				continue
			}
		}
		raw, err := read(root, relative)
		if err != nil {
			return GitBatch{}, err
		}
		evidence.digest = sha256.Sum256(raw)
		if operationID != id && known && previous.digest == evidence.digest {
			validated[operationID] = evidence
			continue
		}
		batch, err := s.decodeGitBatch(raw, operationID)
		if err != nil {
			return GitBatch{}, err
		}
		validated[operationID] = evidence
		if operationID == id {
			current = batch
		}
	}
	s.gitValidated = validated
	if current.ID == "" {
		return current, missing
	}
	return current, nil
}

func (s *Store) gitCancellationRequested(ctx context.Context, id string) (bool, error) {
	name := id + ".json"
	if !operationFile.MatchString(name) {
		return false, domain.Fail("SCHEMA_INVALID", "Invalid Git operation identity.")
	}
	var raw []byte
	err := s.locked(ctx, false, func(root *os.Root) error {
		if root == nil {
			return domain.Fail("RESOURCE_NOT_FOUND", "The Git operation was not found.")
		}
		info, err := root.Lstat("git-operations")
		if err != nil {
			return err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return domain.Fail("IO_FAILED", "A private metadata directory cannot be a link.")
		}
		raw, err = read(root, "git-operations/"+name)
		return err
	})
	if err != nil {
		return false, gitJournalError(id, "read the cancellation flag", err)
	}
	current, err := s.decodeGitBatch(raw, id)
	if err != nil {
		return false, gitJournalError(id, "validate the cancellation record", err)
	}
	return current.Cancel, nil
}

func gitJournalError(id, action string, err error) error {
	problem := gitProblem(err)
	var errno syscall.Errno
	if errors.Is(err, os.ErrNotExist) {
		problem.Code = "RESOURCE_NOT_FOUND"
		problem.Message = "The Git operation record or its directory was not found."
	} else if errors.As(err, &errno) {
		problem.Message = errno.Error()
	}
	return domain.Fail(problem.Code, fmt.Sprintf("Could not %s for Git operation %s. %s", action, id, problem.Message))
}

func (s *Store) updateGit(ctx context.Context, id string, f func(*GitBatch) error) (GitBatch, error) {
	var b GitBatch
	e := s.locked(ctx, true, func(root *os.Root) error {
		var e error
		b, e = s.readGitBatch(root, id)
		if e != nil {
			return e
		}
		if e = f(&b); e != nil {
			return e
		}
		return s.saveGit(root, b)
	})
	return b, e
}
