package application

import (
	"encoding/json"
	"regexp"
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

var validRequestID = regexp.MustCompile(`^req_[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

// LargeSelection allows a larger request only for commands with up to 2048 repository IDs.
func LargeSelection(command string) bool {
	return command == "workspace.handoff-check" || command == "setup.plan"
}
