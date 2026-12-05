package cli

import (
	"bytes"
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"warigari/internal/adapters/storage"
	"warigari/internal/application"
	"warigari/internal/domain"

	"github.com/spf13/cobra"
	"golang.org/x/term"
)

func addVaultCommands(root *cobra.Command, app *application.Service, write func(application.Result), interactive func() bool, yes *bool) {
	vault := &cobra.Command{Use: "vault", Short: "Manage the encrypted credential vault"}
	root.AddCommand(vault)
	for _, item := range []struct {
		use         string
		description string
	}{
		{"status", "Show local vault status without reading credentials"},
		{"list", "List vault entry names without showing values"},
		{"init", "Create a vault and display its one-time recovery code in the terminal"},
		{"add <name>", "Register a credential without replacing an existing entry"},
		{"update <name>", "Change the value, name, or both for an existing credential"},
		{"import <name>", "Create or replace a credential from a hidden prompt or the environment"},
		{"remove <name>", "Remove a credential locally after confirmation"},
		{"unlock", "Remember the vault key in the OS credential store"},
		{"lock", "Forget this device's remembered vault key"},
		{"upload", "Commit the encrypted vault to the connected private catalog after confirmation"},
		{"download", "Download and authenticate the connected catalog's encrypted vault"},
		{"merge-preview", "Review local and remote vault changes by entry"},
		{"merge", "Apply a reviewed vault merge locally"},
		{"restore <name> <backup-name>", "Restore one entry from an encrypted local backup after confirmation"},
		{"run <name> -- <program> [args...]", "Approve a trusted local program and give it one vault credential"},
	} {
		action, _, _ := strings.Cut(item.use, " ")
		command := &cobra.Command{Use: item.use, Short: item.description, Args: cobra.NoArgs}
		var fromEnv, keepBackup, recoveryStdin bool
		var newName, mergeReview string
		var choices []string
		switch action {
		case "add", "update", "import", "remove":
			command.Args = cobra.ExactArgs(1)
		case "restore":
			command.Args = cobra.ExactArgs(2)
		case "run":
			command.Args = cobra.MinimumNArgs(2)
		}
		command.Run = func(cmd *cobra.Command, args []string) {
			fail := func(code, message string) {
				write(application.Failure(application.ID("req"), code, message))
			}
			isTerminal := interactive() && vaultDiagnosticTerminal(cmd)
			request := storage.VaultRequest{Action: action, NewName: newName, KeepBackup: keepBackup}
			if isTerminal {
				request.RecoveryCode = func() ([]byte, error) {
					return readVaultPrompt(cmd, "Vault recovery code")
				}
			}
			if recoveryStdin {
				if terminalInput(cmd.InOrStdin()) {
					fail("INVALID_ARGUMENT", "Pipe the recovery code through standard input or use the hidden terminal prompt.")
					return
				}
				request.RecoveryCode = func() ([]byte, error) { return readVaultRecoveryStdin(cmd.InOrStdin()) }
			}
			if len(args) > 0 {
				request.Provider = args[0]
			}
			switch action {
			case "init", "unlock", "run":
				if !isTerminal {
					fail("USER_SELECTION_REQUIRED", "Use an interactive terminal for this vault operation.")
					return
				}
			case "add", "update", "import":
				renameOnly := action == "update" && newName != "" && !fromEnv
				if (action != "import" || !isTerminal) && !*yes {
					fail("USER_SELECTION_REQUIRED", "Pass --yes to confirm this vault operation.")
					return
				}
				if !isTerminal && !fromEnv && !renameOnly {
					fail("USER_SELECTION_REQUIRED", "Use --from-env for non-interactive credential input.")
					return
				}
				if !renameOnly {
					request.Import = func(environment string) ([]byte, error) {
						if fromEnv {
							value, found := os.LookupEnv(environment)
							if !found || value == "" {
								return nil, domain.Fail("VAULT_ENTRY_MISSING", "The selected environment variable is empty or unavailable.")
							}
							return []byte(value), nil
						}
						return readVaultPrompt(cmd, environment)
					}
				}
			case "upload", "remove", "restore":
				if !*yes {
					fail("USER_SELECTION_REQUIRED", "Pass --yes to confirm this vault operation.")
					return
				}
			case "merge":
				if !*yes || mergeReview == "" {
					fail("USER_SELECTION_REQUIRED", "Pass the --review from vault merge-preview and --yes to confirm the local merge.")
					return
				}
				parsed, err := vaultMergeChoices(choices)
				if err != nil {
					fail("INVALID_ARGUMENT", err.Error())
					return
				}
				request.MergeReview, request.MergeChoices = mergeReview, parsed
			case "download":
				if keepBackup && !*yes {
					fail("USER_SELECTION_REQUIRED", "Pass --yes to accept the remote vault and keep an encrypted backup of local changes.")
					return
				}
			}
			switch action {
			case "init":
				request.NewCode = func() ([]byte, error) { return createVaultCode(cmd) }
			case "restore":
				request.BackupName = args[1]
			case "run":

				if cmd.ArgsLenAtDash() != 1 {
					fail("INVALID_ARGUMENT", "Place -- between the credential name and program.")
					return
				}
				program, err := exec.LookPath(args[1])
				if err != nil {
					fail("DEPENDENCY_MISSING", "The approved program could not be resolved.")
					return
				}
				request.Run = func(environment string, secret []byte, entryNames []string) error {
					return runWithVaultCredential(cmd, program, args[2:], environment, secret, entryNames)
				}
			}
			write(app.CredentialVault(cmd.Context(), request))
		}
		if action == "import" || action == "add" || action == "update" {
			command.Flags().BoolVar(&fromEnv, "from-env", false, "Read only the named variable from the current process environment")
		}
		if action == "update" {
			command.Flags().StringVar(&newName, "name", "", "Rename the entry. Combine with --from-env to replace its value as well.")
		}
		if action == "download" {
			command.Flags().BoolVar(&keepBackup, "keep-backup", false, "Preserve a local encrypted backup before accepting conflicting remote changes")
		}
		if action == "merge" {
			command.Flags().StringVar(&mergeReview, "review", "", "Use the review returned by vault merge-preview")
			command.Flags().StringArrayVar(&choices, "choose", nil, "Resolve a conflicting entry with NAME=local or NAME=remote; repeat for each conflict")
		}
		switch action {
		case "merge-preview", "merge", "list", "add", "update", "import", "remove", "upload", "download", "restore":
			command.Flags().BoolVar(&recoveryStdin, "recovery-stdin", false, "Read one recovery code from a secure standard input pipe")
		}
		vault.AddCommand(command)
	}
}

func vaultMergeChoices(values []string) (map[string]string, error) {
	choices := make(map[string]string, len(values))
	for _, value := range values {
		name, side, _ := strings.Cut(value, "=")
		if name == "" || (side != "local" && side != "remote") || choices[name] != "" {
			return nil, fmt.Errorf("Use one NAME=local or NAME=remote choice per conflicting entry.")
		}
		choices[name] = side
	}
	return choices, nil
}

func readVaultRecoveryStdin(input io.Reader) ([]byte, error) {
	const codeLength = 43
	raw, err := io.ReadAll(io.LimitReader(input, codeLength+3))
	defer clear(raw)
	code := bytes.TrimSuffix(bytes.TrimSuffix(raw, []byte("\n")), []byte("\r"))
	if err != nil || len(raw) > codeLength+2 || len(code) != codeLength {
		return nil, domain.Fail("VAULT_KEY_INVALID", "Standard input must contain one recovery code.")
	}
	return bytes.Clone(code), nil
}

func readVaultPrompt(cmd *cobra.Command, label string) ([]byte, error) {
	input, ok := cmd.InOrStdin().(*os.File)
	if !ok || !term.IsTerminal(int(input.Fd())) || !vaultDiagnosticTerminal(cmd) || cmd.Context().Err() != nil {
		return nil, domain.Fail("USER_SELECTION_REQUIRED", "This vault prompt requires an interactive terminal.")
	}
	if _, err := fmt.Fprintf(cmd.ErrOrStderr(), "%s: ", label); err != nil {
		return nil, err
	}
	value, err := term.ReadPassword(int(input.Fd()))
	_, _ = fmt.Fprintln(cmd.ErrOrStderr())
	if err != nil || cmd.Context().Err() != nil {
		clear(value)
		return nil, domain.Fail("CANCELLED", "The vault prompt did not complete.")
	}
	return value, nil
}

func vaultDiagnosticTerminal(cmd *cobra.Command) bool {
	file, ok := cmd.ErrOrStderr().(*os.File)
	return ok && terminalInput(file)
}

func createVaultCode(cmd *cobra.Command) ([]byte, error) {
	code := storage.NewVaultRecoveryCode()
	defer clear(code)
	if _, err := fmt.Fprintf(cmd.ErrOrStderr(), "Save this vault recovery code somewhere separate from the catalog. It is required on other devices.\n%s\n", code); err != nil {
		return nil, err
	}
	confirmation, err := readVaultPrompt(cmd, "Re-enter the recovery code to confirm")
	if err != nil {
		return nil, err
	}
	if subtle.ConstantTimeCompare(code, confirmation) != 1 {
		clear(confirmation)
		return nil, domain.Fail("VAULT_KEY_INVALID", "The recovery codes did not match.")
	}
	return confirmation, nil
}

func runWithVaultCredential(cmd *cobra.Command, program string, args []string, environment string, secret []byte, entryNames []string) error {
	if _, err := fmt.Fprintf(cmd.ErrOrStderr(), "This program and its children can read %s.\nProgram: %q\nArguments: %q\n", environment, program, args); err != nil {
		return err
	}
	approval, err := readVaultPrompt(cmd, "Type run to approve")
	if err != nil {
		return err
	}
	defer clear(approval)
	if string(approval) != "run" {
		return domain.Fail("CANCELLED", "The program was not approved.")
	}
	child := exec.CommandContext(cmd.Context(), program, args...)
	child.Stdin, child.Stdout, child.Stderr = cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr()
	child.Env = vaultChildEnvironment(child.Environ(), environment, secret, entryNames)
	err = child.Run()
	child.Env = nil
	if errors.Is(cmd.Context().Err(), context.Canceled) {
		return domain.Fail("CANCELLED", "The approved program was cancelled.")
	}
	if err != nil {
		return domain.Fail("VAULT_PROGRAM_FAILED", "The approved program did not complete successfully.")
	}
	return nil
}

func vaultChildEnvironment(inherited []string, environment string, secret []byte, entryNames []string) []string {
	filtered := map[string]bool{"OPENAI_API_KEY": true, "CLOUDFLARE_API_TOKEN": true}
	for _, name := range entryNames {
		filtered[name] = true
	}
	result := make([]string, 0, len(inherited)+1)
	for _, entry := range inherited {
		// Windows drive directory entries begin with '=' and are not vault names.
		name, _, _ := strings.Cut(entry, "=")
		if !filtered[strings.ToUpper(name)] {
			result = append(result, entry)
		}
	}
	return append(result, environment+"="+string(secret))
}
