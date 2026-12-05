package cli

import (
	"io"
	"os"

	"github.com/spf13/cobra"

	"warigari/internal/application"
	"warigari/internal/domain"
)

func addWorkspaceTransferCommands(group *cobra.Command, dispatch commandDispatcher, yes *bool) {
	var category, output, review string
	export := &cobra.Command{Use: "export", Short: "Write a portable workspace or category subtree to a new JSON file", Args: cobra.NoArgs}
	export.Flags().StringVar(&category, "category", "", "Export this category, its descendants, and their ancestors")
	export.Flags().StringVar(&output, "output", "", "New workspace transfer file")
	_ = export.MarkFlagRequired("output")
	export.Run = func(cmd *cobra.Command, _ []string) {
		id := dispatch.effectiveRequestID()
		workspace := *dispatch.workspace
		if workspace == "" {
			dispatch.write(application.Failure(id, "USER_SELECTION_REQUIRED", "Select the workspace with --workspace."))
			return
		}
		result := dispatch.app.ExportWorkspace(cmd.Context(), id, workspace, category)
		if !result.OK {
			dispatch.write(result)
			return
		}
		data, err := domain.Encode(result.Data)
		if err != nil || len(data) > domain.MaxDocumentBytes {
			dispatch.write(application.Failure(id, "SCHEMA_INVALID", "Export a smaller category subtree."))
			return
		}
		file, err := os.OpenFile(output, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if err != nil {
			dispatch.write(application.Failure(id, "PATH_CONFLICT", "Choose a new writable output file. Existing paths are preserved."))
			return
		}
		_, writeErr := file.Write(data)
		closeErr := file.Close()
		if writeErr != nil || closeErr != nil {
			dispatch.write(application.Failure(id, "IO_FAILED", "The workspace transfer file could not be written completely."))
			return
		}
		dispatch.write(application.Success(id, map[string]string{"file": output, "workspaceId": workspace}))
	}
	importCommand := &cobra.Command{Use: "import FILE", Short: "Review a portable workspace file or apply a confirmed review", Args: cobra.ExactArgs(1)}
	importCommand.Flags().StringVar(&review, "expect-review", "", "Exact review returned by the preview of this file")
	importCommand.Run = func(cmd *cobra.Command, args []string) {
		id := dispatch.effectiveRequestID()
		if *yes != (review != "") {
			dispatch.write(application.Failure(id, "USER_SELECTION_REQUIRED", "To apply, pass --yes with the --expect-review from a fresh preview."))
			return
		}
		raw, err := readWorkspaceTransferFile(args[0])
		if err != nil {
			dispatch.write(application.Failure(id, "IO_FAILED", "Provide a readable workspace transfer file of at most 8 MiB."))
			return
		}
		dispatch.write(dispatch.app.ImportWorkspace(cmd.Context(), id, raw, review))
	}
	group.AddCommand(export, importCommand)
}

func readWorkspaceTransferFile(name string) ([]byte, error) {
	info, err := os.Stat(name)
	if err != nil || !info.Mode().IsRegular() || info.Size() > domain.MaxDocumentBytes {
		return nil, io.ErrUnexpectedEOF
	}
	file, err := os.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	actual, err := file.Stat()
	if err != nil || !os.SameFile(info, actual) {
		return nil, io.ErrUnexpectedEOF
	}
	raw, err := io.ReadAll(io.LimitReader(file, domain.MaxDocumentBytes+1))
	if len(raw) > domain.MaxDocumentBytes {
		return nil, io.ErrShortBuffer
	}
	return raw, err
}
