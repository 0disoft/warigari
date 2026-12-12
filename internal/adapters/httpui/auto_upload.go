package httpui

import (
	"errors"
	"net/http"

	"warigari/internal/application"
	"warigari/internal/domain"
)

func (s *Server) catalogAutoUploadHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPut {
		s.fail(w, http.StatusMethodNotAllowed, "INVALID_ARGUMENT", "Use PUT to update automatic catalog upload.")
		return
	}
	var body struct {
		Connection string `json:"connection"`
		Enabled    *bool  `json:"enabled"`
	}
	if !s.decode(w, r, &body) {
		return
	}
	if body.Connection == "" || body.Enabled == nil {
		s.fail(w, http.StatusBadRequest, "INVALID_ARGUMENT", "Supply the observed catalog connection and automatic upload setting.")
		return
	}
	status, err := s.app.SetCatalogAutoUpload(r.Context(), body.Connection, *body.Enabled)
	if err != nil {
		code := "IO_FAILED"
		message := "The automatic catalog upload setting could not be saved."
		var fault *domain.Fault
		if errors.As(err, &fault) {
			code, message = fault.Code, fault.Message
		}
		s.writeCommandResult(w, application.Failure(application.ID("req"), code, message))
		return
	}
	select {
	case s.catalogUploadChanged <- struct{}{}:
	default:
	}
	s.write(w, http.StatusOK, application.Success(application.ID("req"), status))
}
