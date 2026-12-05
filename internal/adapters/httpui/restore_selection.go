package httpui

import (
	"errors"
	"net/http"
	"net/url"
	"time"

	"warigari/internal/application"
)

func (s *Server) restoreSelection(w http.ResponseWriter, r *http.Request) {
	id := application.ID("req")
	switch r.Method {
	case http.MethodGet:
		query, err := url.ParseQuery(r.URL.RawQuery)
		metadata := len(query) == 2 && len(query["view"]) == 1 && query.Get("view") == "metadata"
		if err != nil || (len(query) != 1 && !metadata) || len(query["workspaceId"]) != 1 || query.Get("workspaceId") == "" {
			s.fail(w, 400, "INVALID_ARGUMENT", "Select one workspace for the restore selection.")
			return
		}
		read := s.app.RestoreProjects
		if metadata {
			read = s.app.RestoreProjectMetadata
		}
		s.writeCommandResult(w, read(r.Context(), id, query.Get("workspaceId"), nil, nil))
	case http.MethodPost:
		var body struct {
			Workspace    string   `json:"workspaceId"`
			Revision     *string  `json:"expectedRevision"`
			Repositories []string `json:"repositoryIds"`
			MetadataOnly bool     `json:"metadataOnly"`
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
		save := s.app.RestoreProjects
		if body.MetadataOnly {
			save = s.app.RestoreProjectMetadata
		}
		s.writeCommandResult(w, save(r.Context(), id, body.Workspace, body.Revision, body.Repositories))
	default:
		s.fail(w, 405, "INVALID_ARGUMENT", "Use GET to read or POST to save a restore selection.")
	}
}

func (s *Server) reviewSavedRestore(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		s.fail(w, 405, "INVALID_ARGUMENT", "Use POST to review the saved restore selection.")
		return
	}
	var body struct {
		Workspace string `json:"workspaceId"`
		Revision  string `json:"selectionRevision"`
	}
	if !s.decode(w, r, &body) {
		return
	}
	// The scan and local Git inspection already have individual time limits.
	if err := http.NewResponseController(w).SetWriteDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
		s.fail(w, 500, "IO_FAILED", "The local response deadline could not be cleared.")
		return
	}
	s.writeCommandResult(w, s.app.ReviewSavedRestore(r.Context(), body.Workspace, body.Revision))
}

func (s *Server) restoreInventory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		s.fail(w, 405, "INVALID_ARGUMENT", "Use POST to query a page of the restore inventory.")
		return
	}
	var body struct {
		Workspace    string   `json:"workspaceId"`
		Search       string   `json:"search"`
		Page         int      `json:"page"`
		OnlySelected bool     `json:"onlySelected"`
		Repositories []string `json:"repositoryIds"`
	}
	if s.decode(w, r, &body) {
		s.writeCommandResult(w, s.app.RestoreInventory(r.Context(), body.Workspace, body.Search, body.Page, body.OnlySelected, body.Repositories))
	}
}
