package warigari

// Command request limits shared by the CLI and local HTTP transport.
const (
	DefaultRequestBytes        = 64 << 10
	LargeSelectionRequestBytes = 128 << 10
)

// NeedsConfirmation describes CLI authorization only. It never fills missing
// domain choices or bypasses the shared planner's preconditions.
func NeedsConfirmation(command, mode string) bool {
	if mode != "execute" {
		return false
	}

	for _, entry := range Contracts()["commands"].(map[string]any)["commands"].([]any) {
		c := entry.(map[string]any)
		if c["id"] == command {
			return c["executionConfirmation"] == "required"
		}
	}
	return false
}

func Automation() map[string]any {
	return map[string]any{
		"requestCommand":                  "warigari request --file - --json --non-interactive",
		"requestSchema":                   "urn:warigari:schema:request:1",
		"resultSchema":                    "urn:warigari:schema:result:1",
		"maxRequestBytes":                 DefaultRequestBytes,
		"confirmationFlag":                "--yes",
		"explicitSelectionCommands":       []string{"plan.apply", "plan.cancel", "plan.resolve", "operation.resume", "operation.cancel", "operation.retry"},
		"requestOwnsIdentityAndWorkspace": true,
		"interactiveLoginAllowed":         false,
	}
}
