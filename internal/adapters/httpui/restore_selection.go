package httpui

import (
	"net/http"
	"net/url"

	"warigari/internal/application"
)

func (s *Server) restoreSelection(w http.ResponseWriter, r *http.Request) {
	id := application.ID("req")
	switch r.Method {
	case http.MethodGet:
		query, err := url.ParseQuery(r.URL.RawQuery)
		if err != nil || len(query) != 1 || len(query["workspaceId"]) != 1 || query.Get("workspaceId") == "" {
			s.fail(w, 400, "INVALID_ARGUMENT", "Select one workspace for the restore selection.")
			return
		}
		s.writeCommandResult(w, s.app.RestoreProjects(r.Context(), id, query.Get("workspaceId"), nil, nil))
	case http.MethodPost:
		var body struct {
			Workspace    string   `json:"workspaceId"`
			Revision     *string  `json:"expectedRevision"`
			Repositories []string `json:"repositoryIds"`
		}
		if r.URL.RawQuery != "" {
			s.fail(w, 400, "INVALID_ARGUMENT", "Send restore selection fields in the request body.")
			return
		}
		if !s.decode(w, r, &body) {
			return
		}
		if body.Workspace == "" || body.Revision == nil || body.Repositories == nil {
			s.fail(w, 400, "INVALID_ARGUMENT", "Provide a workspace, its observed revision, and the selected repository IDs.")
			return
		}
		s.writeCommandResult(w, s.app.RestoreProjects(r.Context(), id, body.Workspace, body.Revision, body.Repositories))
	default:
		s.fail(w, 405, "INVALID_ARGUMENT", "Use GET to read or POST to save a restore selection.")
	}
}
