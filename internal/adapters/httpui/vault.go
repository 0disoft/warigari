package httpui

import (
	"errors"
	"net/http"
	"time"
	"warigari/internal/adapters/storage"
	"warigari/internal/application"
)

type vaultBody struct {
	Action       string            `json:"action"`
	Name         string            `json:"name,omitempty"`
	NewName      string            `json:"newName,omitempty"`
	Value        *string           `json:"value,omitempty"`
	RecoveryCode string            `json:"recoveryCode,omitempty"`
	Revision     string            `json:"revision,omitempty"`
	Confirmed    bool              `json:"confirmed,omitempty"`
	KeepBackup   bool              `json:"keepBackup,omitempty"`
	Review       string            `json:"review,omitempty"`
	Choices      map[string]string `json:"choices,omitempty"`
}

func (body vaultBody) valid() bool {
	entryRequest := body.Name != "" && body.Revision != ""
	noEntryFields := body.Name == "" && body.NewName == "" && body.Value == nil && body.Revision == ""
	switch body.Action {
	case "download":
		return noEntryFields && len(body.Choices) == 0 &&
			((!body.KeepBackup && !body.Confirmed && body.Review == "") ||
				(body.KeepBackup && body.Confirmed && body.Review != ""))
	case "merge":
		return noEntryFields && !body.KeepBackup && body.Confirmed && body.Review != ""
	}
	if body.KeepBackup || body.Review != "" || len(body.Choices) != 0 {
		return false
	}
	switch body.Action {
	case "list", "merge-preview":
		return noEntryFields && !body.Confirmed
	case "unlock":
		return noEntryFields && !body.Confirmed && body.RecoveryCode != ""
	case "lock":
		return noEntryFields && !body.Confirmed && body.RecoveryCode == ""
	case "upload":
		return body.Name == "" && body.NewName == "" && body.Value == nil && body.Confirmed
	case "add":
		return entryRequest && body.NewName == "" && body.Value != nil && !body.Confirmed
	case "update":
		return entryRequest && (body.NewName != "" || body.Value != nil) && !body.Confirmed
	case "remove":
		return entryRequest && body.NewName == "" && body.Value == nil && body.Confirmed
	default:
		return false
	}
}

func (s *Server) vaultHandler(w http.ResponseWriter, r *http.Request) {
	if r.URL.RawQuery != "" {
		s.fail(w, http.StatusBadRequest, "INVALID_ARGUMENT", "Vault requests do not accept URL parameters.")
		return
	}
	switch r.Method {
	case http.MethodGet:
		s.writeVaultResult(w, s.app.CredentialVault(r.Context(), storage.VaultRequest{Action: "status"}))
	case http.MethodPost:
		var body vaultBody
		if !s.decode(w, r, &body) {
			return
		}
		if !body.valid() {
			s.fail(w, http.StatusBadRequest, "INVALID_ARGUMENT", "Provide valid vault action fields and any required confirmation.")
			return
		}
		if body.Action == "upload" || body.Action == "download" || body.Action == "merge-preview" || body.Action == "merge" {
			if err := http.NewResponseController(w).SetWriteDeadline(time.Time{}); err != nil && !errors.Is(err, http.ErrNotSupported) {
				s.fail(w, http.StatusServiceUnavailable, "IO_FAILED", "The vault transfer response could not be prepared.")
				return
			}
		}
		request := storage.VaultRequest{
			Action: body.Action, Provider: body.Name, NewName: body.NewName, ExpectedRevision: body.Revision,
			KeepBackup: body.KeepBackup, MergeReview: body.Review, MergeChoices: body.Choices,
		}
		if body.RecoveryCode != "" {
			request.RecoveryCode = func() ([]byte, error) { return []byte(body.RecoveryCode), nil }
		}
		if body.Value != nil {
			request.Import = func(string) ([]byte, error) { return []byte(*body.Value), nil }
		}
		s.writeVaultResult(w, s.app.CredentialVault(r.Context(), request))
	default:
		s.fail(w, http.StatusMethodNotAllowed, "INVALID_ARGUMENT", "Use GET for vault status or POST for a vault action.")
	}
}

func (s *Server) writeVaultResult(w http.ResponseWriter, result application.Result) {
	if status, ok := result.Data.(storage.VaultStatus); ok {
		result.Data = struct {
			storage.VaultStatus
			NamedEntryFormat bool `json:"namedEntryFormat"`
		}{status, status.NamedEntryFormat}
	}
	s.writeCommandResult(w, result)
}
