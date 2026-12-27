package application

import (
	"encoding/json"
	"warigari/internal/domain"
)

type Request struct {
	APIVersion  int            `json:"apiVersion"`
	RequestID   string         `json:"requestId"`
	Command     string         `json:"command"`
	WorkspaceID string         `json:"workspaceId,omitempty"`
	Mode        string         `json:"mode"`
	Arguments   map[string]any `json:"arguments"`
}

// DecodeRequest is shared with the HTTP adapter to reject duplicate JSON members.
func DecodeRequest(data []byte) (Request, error) {
	var request Request
	value, err := domain.Parse(data)
	if err != nil {
		return request, err
	}
	v, err := domain.DefaultValidator()
	if err != nil {
		return request, domain.Fail("INTERNAL_ERROR", "Embedded contracts are unavailable.")
	}
	if err = v.Check("request", value, nil); err != nil {
		return request, err
	}
	if err := json.Unmarshal(data, &request); err != nil {
		return request, domain.Fail("SCHEMA_INVALID", "The request envelope is malformed.")
	}
	return request, nil
}

// LargeSelection allows a larger request only for commands with up to 2048 repository IDs.
func LargeSelection(command string) bool {
	return command == "workspace.handoff-check" || command == "setup.plan"
}
