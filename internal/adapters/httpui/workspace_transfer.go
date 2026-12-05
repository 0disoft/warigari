package httpui

import (
	"io"
	"mime"
	"net/http"
	"net/url"

	"warigari/internal/application"
	"warigari/internal/domain"
)

func (s *Server) workspaceTransfer(w http.ResponseWriter, r *http.Request) {
	id := application.ID("req")
	switch r.Method {
	case http.MethodGet:
		query, err := url.ParseQuery(r.URL.RawQuery)
		workspace, category := query["workspaceId"], query["categoryId"]
		if err != nil || len(workspace) != 1 || workspace[0] == "" || len(category) > 1 ||
			(len(query) != 1 && !(len(query) == 2 && len(category) == 1)) {
			s.fail(w, 400, "INVALID_ARGUMENT", "Select a workspace and optionally a category to export.")
			return
		}
		s.writeCommandResult(w, s.app.ExportWorkspace(r.Context(), id, workspace[0], query.Get("categoryId")))
	case http.MethodPost:
		media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || media != "application/json" || r.URL.RawQuery != "" {
			s.fail(w, 400, "INVALID_ARGUMENT", "Send the workspace transfer file as application/json.")
			return
		}
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, domain.MaxDocumentBytes))
		if err != nil {
			s.fail(w, 400, "SCHEMA_INVALID", "The workspace transfer is unreadable or exceeds 8 MiB.")
			return
		}
		s.writeCommandResult(w, s.app.ImportWorkspace(r.Context(), id, raw, r.Header.Get("X-Warigari-Import-Review")))
	default:
		s.fail(w, 405, "INVALID_ARGUMENT", "Use GET to export or POST to review or apply a workspace transfer.")
	}
}
