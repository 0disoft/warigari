package httpui

import (
	"io"
	"mime"
	"net/http"
	"net/url"

	"warigari/internal/application"
	"warigari/internal/domain"
)

func (s *Server) workspaceBundle(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		s.fail(w, 405, "INVALID_ARGUMENT", "Use POST to export or review a workspace bundle.")
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(query["phase"]) != 1 || (len(query) != 1 && !(len(query) == 2 && len(query["approve"]) > 0)) {
		s.fail(w, 400, "INVALID_ARGUMENT", "Select one workspace bundle phase.")
		return
	}
	id := application.ID("req")
	phase := query.Get("phase")
	review := r.Header.Get("X-Warigari-Import-Review")
	if phase == "export" {
		if len(query) != 1 || review != "" {
			s.fail(w, 400, "INVALID_ARGUMENT", "Export uses a workspace and optional repository selections.")
			return
		}
		var options application.BundleExportOptions
		if s.decode(w, r, &options) {
			s.writeCommandResult(w, s.app.ExportWorkspaceBundle(r.Context(), id, options))
		}
		return
	}
	media, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || media != "application/json" {
		s.fail(w, 400, "INVALID_ARGUMENT", "Send the workspace bundle as application/json.")
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, domain.MaxDocumentBytes))
	if err != nil {
		s.fail(w, 400, "SCHEMA_INVALID", "The workspace bundle is unreadable or exceeds 8 MiB.")
		return
	}
	s.writeCommandResult(w, s.app.ImportWorkspaceBundle(r.Context(), id, raw, phase, review, query["approve"]))
}
