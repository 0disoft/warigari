package httpui

import "net/http"

func (s *Server) publicationPreview(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		s.fail(w, 405, "INVALID_ARGUMENT", "Use POST to review a first publication.")
		return
	}
	var body struct {
		WorkspaceID  string `json:"workspaceId"`
		RelativePath string `json:"relativePath"`
		Owner        string `json:"owner"`
		Name         string `json:"name"`
	}
	if !s.decode(w, r, &body) {
		return
	}
	s.writeCommandResult(w, s.app.ReviewPublication(r.Context(), body.WorkspaceID, body.RelativePath, body.Owner, body.Name))
}
