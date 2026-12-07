package cli

import (
	"github.com/spf13/cobra"

	"warigari/internal/adapters/storage"
	"warigari/internal/application"
)

func addReposCommands(group *cobra.Command, dispatch commandDispatcher, yes *bool) {
	var selected []string
	var output string
	export := &cobra.Command{Use: "repos-export", Short: "Export selected published commits as a Git .repos file", Args: cobra.NoArgs}
	export.Flags().StringArrayVar(&selected, "repo", nil, "Repository ID to export; repeat to select more")
	_ = export.MarkFlagRequired("repo")
	export.Flags().StringVar(&output, "output", "", "Write YAML to a new .repos file")
	export.Run = func(cmd *cobra.Command, _ []string) {
		result := dispatch.result(cmd, "workspace.repos-export", "execute", map[string]any{"repositoryIds": selected})
		if data, ok := result.Data.(application.ReposExport); result.OK && ok && output != "" {
			result = saveTransferBytes(result, output, []byte(data.Document))
		}
		dispatch.write(result)
	}

	var review, manifest string
	load := &cobra.Command{Use: "repos-import FILE", Short: "Review a Git .repos file, then import its catalog entries", Args: cobra.ExactArgs(1)}
	load.Flags().StringVar(&review, "expect-review", "", "Exact review returned by the preview")
	load.Flags().StringVar(&manifest, "manifest-output", "", "Export the reviewed manifest to a new file during the preview")
	load.Run = func(cmd *cobra.Command, args []string) {
		requestID := dispatch.effectiveRequestID()
		if *yes != (review != "") || (manifest != "" && *yes) {
			dispatch.write(application.Failure(requestID, "USER_SELECTION_REQUIRED", "Apply an approved preview with --yes and --expect-review. Manifest export is available during the preview."))
			return
		}
		raw, err := readWorkspaceTransferFile(args[0])
		if err != nil || len(raw) > storage.ReposDocumentLimit {
			dispatch.write(application.Failure(requestID, "IO_FAILED", "Choose a readable .repos file of at most 48 KiB."))
			return
		}
		input := map[string]any{"document": string(raw)}
		mode := "plan"
		if *yes {
			mode = "execute"
			input["review"] = review
		}
		result := dispatch.result(cmd, "workspace.repos-import", mode, input)
		if data, ok := result.Data.(storage.ReposImport); result.OK && ok && manifest != "" {
			if data.Manifest == nil || len(data.Conflicts) != 0 {
				result = application.Failure(result.RequestID, "PLAN_BLOCKED", "Resolve all conflicts before exporting the restore manifest.")
			} else {
				export := result
				export.Data = data.Manifest
				if saved := saveTransferResult(export, manifest); !saved.OK {
					result = saved
				}
			}
		}
		dispatch.write(result)
	}
	group.AddCommand(export, load)
}
