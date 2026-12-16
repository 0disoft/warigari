package application

import "context"

func (s *Service) EditorWorkspace(ctx context.Context, id, profile, output string) Result {
	if !validRequestID.MatchString(id) {
		return Failure(id, "INVALID_ARGUMENT", "Invalid request ID.")
	}
	store, err := s.stateStore()
	if err != nil {
		return failResult(id, err)
	}
	out, err := store.EditorWorkspace(ctx, profile, output)
	if err != nil {
		return failResult(id, err)
	}
	return Success(id, out)
}

func (s *Service) BackupMetadata(ctx context.Context, id, backup, workspace, repo string) Result {
	store, err := s.stateStore()
	if err != nil {
		return failResult(id, err)
	}
	args, err := store.BackupMetadata(ctx, backup, workspace, repo)
	if err != nil {
		return failResult(id, err)
	}
	return Success(id, args)
}
