package httpui

import (
	"net/http"

	"warigari/internal/adapters/storage"
)

func (s *Server) publicationPreview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		s.fail(w, 405, "INVALID_ARGUMENT", "Use POST to review a first publication.")
		return
	}
	var body struct {
		WorkspaceID string `json:"workspaceId"`
		storage.PublishDestination
	}
	if !s.decode(w, r, &body) {
		return
	}
	s.writeCommandResult(w, s.app.ReviewPublication(r.Context(), body.WorkspaceID, body.PublishDestination))
}
