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
