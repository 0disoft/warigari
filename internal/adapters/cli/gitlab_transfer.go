package cli

import (
	"os"

	"github.com/spf13/cobra"
	"warigari/internal/application"
	"warigari/internal/domain"
)

func addGitLabTransferCommands(group *cobra.Command, dispatch commandDispatcher, yes *bool) {
	var exportIDs, approved []string
	var output, review string
	var catalog bool
	export := &cobra.Command{Use: "gitlab-export", Short: "Export explicitly selected GitLab mappings", Args: cobra.NoArgs}
	export.Flags().StringArrayVar(&exportIDs, "repository", nil, "Repository with a GitLab mapping; repeat to select more")
	_ = export.MarkFlagRequired("repository")
	export.Flags().StringVar(&output, "output", "", "Write the GitLab transfer document to a new file")
	export.Run = func(cmd *cobra.Command, _ []string) {
		writer := dispatch
		writer.write = func(result application.Result) {
			if result.OK && output != "" {
				raw, err := domain.Encode(result.Data)
				if err != nil {
					dispatch.write(application.Failure(result.RequestID, "SCHEMA_INVALID", "The transfer document cannot be encoded."))
					return
				}
				file, err := os.OpenFile(output, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
				if err != nil {
					dispatch.write(application.Failure(result.RequestID, "PATH_CONFLICT", "Choose a new writable export file."))
					return
				}
				_, writeErr := file.Write(raw)
				closeErr := file.Close()
				if writeErr != nil || closeErr != nil {
					dispatch.write(application.Failure(result.RequestID, "IO_FAILED", "The GitLab transfer file could not be written completely."))
					return
				}
			}
			dispatch.write(result)
		}
		writer.run(cmd, "workspace.gitlab-export", "execute", map[string]any{"repositoryIds": exportIDs})
	}
	load := &cobra.Command{Use: "gitlab-import [FILE]", Short: "Review GitLab mappings from a file or the accepted private catalog", Args: cobra.MaximumNArgs(1)}
	load.Flags().BoolVar(&catalog, "catalog", false, "Review mappings from the accepted private catalog instead of a file")
	load.Flags().StringVar(&review, "expect-review", "", "Review digest from the import preview")
	load.Flags().StringArrayVar(&approved, "repository", nil, "Approve this repository's mapping; repeat to approve more")
	load.Run = func(cmd *cobra.Command, args []string) {
		id := dispatch.effectiveRequestID()
		if *yes != (review != "") || *yes != (len(approved) != 0) {
			dispatch.write(application.Failure(id, "USER_SELECTION_REQUIRED", "To apply, pass --yes, --expect-review, and explicit --repository IDs."))
			return
		}
		if catalog == (len(args) == 1) {
			dispatch.write(application.Failure(id, "INVALID_ARGUMENT", "Choose a GitLab transfer file or --catalog."))
			return
		}
		input := map[string]any{}
		if catalog {
			input["catalog"] = true
		} else {
			raw, err := readWorkspaceTransferFile(args[0])
			if err != nil || len(raw) > 56<<10 {
				dispatch.write(application.Failure(id, "IO_FAILED", "Provide a readable GitLab transfer file of at most 56 KiB."))
				return
			}
			input["document"] = string(raw)
		}
		mode := "plan"
		if *yes {
			mode = "execute"
			input["review"], input["repositoryIds"] = review, approved
		}
		dispatch.run(cmd, "workspace.gitlab-import", mode, input)
	}
	group.AddCommand(export, load)
}
