package httpui

import (
	"context"
	"errors"
	"net/http"
	"os/exec"
	"strings"
	"time"
	"warigari/internal/application"
)

func (s *Server) workspaceFolder(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		s.fail(w, 405, "INVALID_ARGUMENT", "Use POST for workspace folder requests.")
		return
	}
	var body struct {
		Action      string `json:"action"`
		Path        string `json:"path"`
		Name        string `json:"name"`
		WorkspaceID string `json:"workspaceId"`
	}
	if !s.decode(w, r, &body) {
		return
	}
	switch {
	case body.Action == "choose" && body.Path == "" && body.Name == "" && body.WorkspaceID == "":
		s.chooseWorkspaceFolder(w, r)
	case body.Action == "inspect" && body.Path != "" && body.Name == "":
		s.writeCommandResult(w, s.app.InspectWorkspaceFolder(r.Context(), body.WorkspaceID, body.Path))
	case body.Action == "create" && body.Path != "" && body.Name != "":
		s.writeCommandResult(w, s.app.CreateWorkspaceFolder(r.Context(), body.WorkspaceID, body.Path, body.Name))
	default:
		s.fail(w, 400, "INVALID_ARGUMENT", "Choose, inspect, or create a workspace folder with the matching fields.")
	}
}

func (s *Server) chooseWorkspaceFolder(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	if s.pickingWorkspaceFolder {
		s.mu.Unlock()
		s.fail(w, 409, "STATE_LOCKED", "A workspace folder dialog is already open.")
		return
	}
	s.pickingWorkspaceFolder = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		s.pickingWorkspaceFolder = false
		s.mu.Unlock()
	}()

	if err := http.NewResponseController(w).SetWriteDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
		s.fail(w, 500, "IO_FAILED", "The local service could not open a folder dialog.")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Minute)
	defer cancel()
	folder, err := selectWorkspaceFolder(ctx)
	if err != nil {
		s.fail(w, 503, "IO_FAILED", "The system folder dialog could not be opened or completed.")
		return
	}
	s.write(w, 200, application.Success(application.ID("req"), map[string]string{"path": folder}))
}

func pickerOutput(cmd *exec.Cmd, cancelCode int) (string, error) {
	output, err := cmd.Output()
	var exit *exec.ExitError
	if cancelCode != 0 && errors.As(err, &exit) && exit.ExitCode() == cancelCode {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimRight(string(output), "\r\n"), nil
}
