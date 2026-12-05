package application

import "context"

func (s *Service) RestoreProjects(ctx context.Context, id, workspace string, expected *string, ids []string) Result {
	if expected != nil && *expected != "" && !sha256Revision.MatchString(*expected) {
		return Failure(id, "INVALID_ARGUMENT", "Use the revision returned by the restore selection read.")
	}
	store, err := s.stateStore()
	if err != nil {
		return failResult(id, err)
	}
	result, err := store.RestoreProjects(ctx, workspace, expected, ids)
	if err != nil {
		return failResult(id, err)
	}
	return Success(id, result)
}
