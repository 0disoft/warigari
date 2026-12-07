package cli

import (
	"errors"
	"os"

	"github.com/spf13/cobra"

	"warigari/internal/application"
	"warigari/internal/domain"
)

func addRestoreManifestCommands(group *cobra.Command, dispatch commandDispatcher) {
	var selected []string
	var output string
	capture := &cobra.Command{Use: "restore-manifest", Short: "Capture full commits from verified repository bindings", Args: cobra.NoArgs}
	capture.Flags().StringArrayVar(&selected, "repo", nil, "Repository ID to capture; repeat for multiple projects")
	_ = capture.MarkFlagRequired("repo")
	capture.Flags().StringVar(&output, "output", "", "Write the manifest to a new file")
	capture.Run = func(cmd *cobra.Command, _ []string) {
		result := dispatch.result(cmd, "workspace.restore-manifest", "execute", map[string]any{"repositoryIds": selected})
		dispatch.write(saveTransferResult(result, output))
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
	group.AddCommand(capture, inspect)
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
