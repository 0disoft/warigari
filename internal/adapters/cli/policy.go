package cli

import (
	"encoding/json"
	"strings"
	"sync"
	"warigari"
	"warigari/internal/application"
	"warigari/internal/domain"

	"github.com/spf13/cobra"
)

type commandMeta struct {
	ID     string
	Words  string
	Scope  string
	Effect string
}

var (
	commandMetaOnce    sync.Once
	commandMetaByWords map[string]commandMeta
	commandMetaByID    map[string]commandMeta
)

func loadCommandMeta() {
	commandMetaOnce.Do(func() {
		commandMetaByWords = map[string]commandMeta{}
		commandMetaByID = map[string]commandMeta{}
		var inventory struct {
			Commands []commandMeta
		}
		raw, _ := json.Marshal(warigari.Contracts()["commands"])
		_ = json.Unmarshal(raw, &inventory)
		for _, c := range inventory.Commands {
			commandMetaByWords[c.Words] = c
			commandMetaByID[c.ID] = c
		}
		for _, word := range []string{"environment shell", "environment exec"} {
			commandMetaByWords[word] = commandMetaByID["environment.show"]
		}
		commandMetaByWords["transfer export"] = commandMeta{Scope: "workspace", Effect: "write"}
		for _, action := range []string{"import", "restore", "resume"} {
			commandMetaByWords["transfer "+action] = commandMeta{Scope: "global", Effect: "write"}
		}
		// Session shortcuts dispatch the same reviewed profile operations.
		commandMetaByWords["session compare"] = commandMetaByID["profile.restore-overview"]
		commandMetaByWords["session review"] = commandMetaByID["profile.restore-overview"]
		commandMetaByWords["session resume"] = commandMetaByID["profile.apply"]
	})
}

func commandScope(id string) string {
	loadCommandMeta()
	if meta, ok := commandMetaByID[id]; ok {
		return meta.Scope
	}
	return "global"
}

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
	loadCommandMeta()
	scope, effect := "global", "read"
	if meta, ok := commandMetaByWords[name]; ok {
		scope, effect = meta.Scope, meta.Effect
	}
	// Approved jobs use the v2 envelope outside the v1 command catalog.
	if name == "job submit" {
		scope, effect = "workspace", "mutation"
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
