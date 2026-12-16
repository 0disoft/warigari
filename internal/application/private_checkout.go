package application

import "context"

func (s *Service) PrivateCheckout(ctx context.Context, id, host, url, destination, review string, yes bool) Result {
	if !validRequestID.MatchString(id) || yes != (review != "") {
		return Failure(id, "INVALID_ARGUMENT", "Use --review and --yes together after preview.")
	}
	store, err := s.stateStore()
	if err != nil {
		return failResult(id, err)
	}
	out, err := store.PrivateCheckout(ctx, host, url, destination, review)
	if err != nil {
		return failResult(id, err)
	}
	return Success(id, out)
}
