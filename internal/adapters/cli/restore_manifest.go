package cli

import (
	"errors"
	"os"

	"github.com/spf13/cobra"

	"warigari/internal/adapters/storage"
	"warigari/internal/application"
	"warigari/internal/domain"
)

func addRestoreManifestCommands(group *cobra.Command, dispatch commandDispatcher) {
	var projects []string
	var protocol string
	var groups bool
	check := &cobra.Command{Use: "handoff-check", Short: "Check local work and verify published commits for selected or linked projects", Args: cobra.NoArgs,
		Run: func(cmd *cobra.Command, _ []string) {
			args := map[string]any{"transport": protocol}
			if groups {
				args["includeGroups"] = true
			}
			if len(projects) > 0 {
				args["repositoryIds"] = projects
			}
			dispatch.run(cmd, "workspace.handoff-check", "execute", args)
		}}
	check.Flags().BoolVar(&groups, "groups", false, "Group verified commits into reviewable sessions")
	check.Flags().StringArrayVar(&projects, "repo", nil, "Repository ID, repeat to limit checks to a subset")
	check.Flags().StringVar(&protocol, "transport", "https", "Git transport (https or ssh)")
	group.AddCommand(check)
	for _, name := range []string{"restore-manifest", "restore-capture"} {
		var selected []string
		var output, transport string
		capture := &cobra.Command{Use: name, Short: "Verify full commits from selected repository bindings", Args: cobra.NoArgs}
		capture.Flags().StringArrayVar(&selected, "repo", nil, "Repository ID to verify; repeat for multiple projects")
		_ = capture.MarkFlagRequired("repo")
		capture.Flags().StringVar(&transport, "transport", "", "Verify through HTTPS (default) or SSH: https, ssh")
		capture.Flags().StringVar(&output, "output", "", "Write the verified manifest to a new file")
		capture.Run = func(cmd *cobra.Command, _ []string) {
			args := map[string]any{"repositoryIds": selected}
			if transport != "" {
				args["transport"] = transport
			}
			result := dispatch.result(cmd, "workspace."+name, "execute", args)
			if name == "restore-manifest" {
				dispatch.write(saveTransferResult(result, output))
				return
			}
			if report, ok := result.Data.(storage.RestoreCapture); result.OK && ok && output != "" && len(report.Manifest.Entries) > 0 {
				data, err := domain.Encode(report.Manifest)
				if err != nil {
					dispatch.write(application.Failure(result.RequestID, "IO_FAILED", "The verified manifest could not be encoded."))
					return
				}
				result = saveTransferBytes(result, output, data)
			}
			dispatch.write(result)
		}
		group.AddCommand(capture)
	}

	inspect := &cobra.Command{Use: "restore-pinned FILE", Short: "Review reuse, binding, or cloning at the versions in a restore manifest", Args: cobra.ExactArgs(1)}
	inspect.Run = func(cmd *cobra.Command, args []string) {
		id := dispatch.effectiveRequestID()
		raw, err := readWorkspaceTransferFile(args[0])
		if err != nil {
			dispatch.write(application.Failure(id, "IO_FAILED", "Choose a readable restore manifest file of at most 8 MiB."))
			return
		}
		data, err := domain.Parse(raw)
		if err != nil {
			dispatch.write(application.Failure(id, "SCHEMA_INVALID", "Choose the JSON data returned by restore-manifest."))
			return
		}
		dispatch.run(cmd, "workspace.restore-pinned", "execute", map[string]any{"manifest": data})
	}
	group.AddCommand(inspect)
}

func saveTransferResult(result application.Result, output string) application.Result {
	if !result.OK || output == "" {
		return result
	}
	data, err := domain.Encode(result.Data)
	if err != nil {
		return application.Failure(result.RequestID, "IO_FAILED", "Could not encode the export.")
	}
	return saveTransferBytes(result, output, data)
}

func saveTransferBytes(result application.Result, output string, data []byte) application.Result {
	err := writeNewTransferFile(output, data)
	var fault *domain.Fault
	if errors.As(err, &fault) {
		return application.Failure(result.RequestID, fault.Code, fault.Message)
	}
	return result
}

// writeNewTransferFile reserves the destination before writing and never replaces it.
func writeNewTransferFile(path string, data []byte) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return domain.Fail("PATH_CONFLICT", "Choose a new writable output file. Existing paths are preserved.")
	}
	_, writeErr := file.Write(data)
	closeErr := file.Close()
	if writeErr != nil || closeErr != nil {
		return domain.Fail("IO_FAILED", "The transfer file could not be written completely.")
	}
	return nil
}
