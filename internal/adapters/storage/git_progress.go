package storage

import (
	"context"
	"errors"
	"os"
	"strings"

	"warigari/internal/domain"
)

// New Git runs derive their journal key from the immutable reviewed plan.
// Older journals retain their original IDs and remain available in history.
func gitOperationID(planID string) string {
	return "op_" + strings.TrimPrefix(planID, "plan_")
}

type GitProgress struct {
	ID    string            `json:"id"`
	State string            `json:"state"`
	Items []GitProgressItem `json:"items"`
}

type GitProgressItem struct {
	EntityID string             `json:"entityId"`
	State    string             `json:"status"`
	Error    *domain.Diagnostic `json:"error"`
}

func (s *Store) GitProgress(ctx context.Context, planID string) (*GitProgress, error) {
	id := gitOperationID(planID)
	if !strings.HasPrefix(planID, "plan_") || !gitOperationPattern.MatchString(id) {
		return nil, domain.Fail("INVALID_ARGUMENT", "Provide one valid Git plan ID.")
	}
	var progress *GitProgress
	err := s.locked(ctx, false, func(root *os.Root) error {
		if root == nil {
			return nil
		}
		dir, err := root.Lstat("git-operations")
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !dir.IsDir() {
			return domain.Fail("IO_FAILED", "A private metadata directory cannot be a link.")
		}
		batch, err := s.readGitBatchFile(root, id)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if batch.Plan.Plan.ID != planID {
			return domain.Fail("SCHEMA_INVALID", "The Git journal does not match the requested plan.")
		}
		progress = &GitProgress{ID: batch.ID, State: batch.State, Items: make([]GitProgressItem, 0, len(batch.Items))}
		for _, item := range batch.Items {
			progress.Items = append(progress.Items, GitProgressItem{EntityID: item.EntityID, State: item.State, Error: item.Error})
		}
		return nil
	})
	return progress, err
}
