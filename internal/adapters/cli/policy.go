package cli

import (
	"encoding/json"
	"github.com/spf13/cobra"
	"strings"
	"warigari"
	"warigari/internal/application"
	"warigari/internal/domain"
)

func validateFlags(cmd *cobra.Command, workspace, requestID string, jsonMode bool) error {
	if requestID != "" && !application.ValidRequestID(requestID) {
		return domain.Fail("INVALID_ARGUMENT", "Use a valid req_UUID request ID.")
	}
	if cmd.Context().Err() != nil {
		return domain.Fail("CANCELLED", "The command was cancelled before execution.")
	}
	name := strings.TrimSpace(strings.TrimPrefix(cmd.CommandPath(), cmd.Root().Name()))
	if strings.HasPrefix(cmd.Name(), "__complete") && jsonMode {
		return domain.Fail("INVALID_ARGUMENT", "Internal shell completion uses its raw protocol; use completion SHELL --json to export a script.")
	}
	if name == "request" {
		if cmd.Flags().Changed("workspace") || cmd.Flags().Changed("request-id") {
			return domain.Fail("INVALID_ARGUMENT", "The request document owns requestId and workspaceId; omit the wrapper flags.")
		}
		return nil
	}
	var inventory struct {
		Commands []struct{ ID, Words, Scope, Effect string }
	}
	raw, _ := json.Marshal(warigari.Contracts()["commands"])
	_ = json.Unmarshal(raw, &inventory)
	scope, effect := "global", "read"
	for _, c := range inventory.Commands {
		if c.Words == name {
			scope, effect = c.Scope, c.Effect
		}
	}
	optionalWorkspace := name == "plan apply" || name == "plan show" || name == "plan cancel" || name == "plan resolve"
	if scope == "global" && !optionalWorkspace && cmd.Flags().Changed("workspace") {
		return domain.Fail("INVALID_ARGUMENT", "This command is global; omit --workspace.")
	}
	if cmd.Flags().Changed("yes") && (effect == "read" || name == "ui" || name == "auth login" || strings.HasPrefix(name, "completion")) {
		return domain.Fail("INVALID_ARGUMENT", "This command does not accept mutation confirmation.")
	}
	if name == "repo clone" && !cmd.Flags().Changed("github") && (cmd.Flags().Changed("name") || cmd.Flags().Changed("category")) {
		return domain.Fail("INVALID_ARGUMENT", "Name/category overrides apply only to an explicit --github source; catalog IDs own their existing placement.")
	}
	return nil
}
