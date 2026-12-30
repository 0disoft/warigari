package cli

import (
	"github.com/spf13/cobra"

	"warigari/internal/application"
)

func addWorkspaceBundleCommands(group *cobra.Command, dispatch commandDispatcher, yes *bool) {
	var options application.BundleExportOptions
	var output string
	export := &cobra.Command{Use: "bundle-export", Short: "Export workspace structure, selected commits, and optional GitLab mappings", Args: cobra.NoArgs}
	export.Flags().StringVar(&options.CategoryID, "category", "", "Limit the bundle to a category subtree")
	export.Flags().StringArrayVar(&options.Pins, "repo", nil, "Repository ID to pin; repeat to select multiple commits")
	export.Flags().StringArrayVar(&options.Mappings, "gitlab", nil, "Repository ID whose GitLab mapping to include")
	export.Flags().StringVar(&options.Transport, "transport", "", "Verify pins through HTTPS (default) or SSH: https, ssh")
	export.Flags().StringVar(&output, "output", "", "Write a new bundle file")
	export.Run = func(cmd *cobra.Command, _ []string) {
		options.WorkspaceID = *dispatch.workspace
		result := dispatch.app.ExportWorkspaceBundle(cmd.Context(), dispatch.effectiveRequestID(), options)
		dispatch.write(saveTransferResult(result, output))
	}

	var phase, expected string
	var heads bool
	var approved []string
	importBundle := &cobra.Command{Use: "bundle-import FILE", Short: "Review structure, mappings, or pinned checkouts from a workspace bundle", Args: cobra.ExactArgs(1)}
	importBundle.Flags().BoolVar(&heads, "include-checkout-heads", false, "Include observed commits with --phase checkout-overview")
	importBundle.Flags().StringVar(&phase, "phase", "structure", "Choose structure, mappings, checkouts, or checkout-overview")
	importBundle.Flags().StringVar(&expected, "expect-review", "", "Apply the exact preview of this file and phase")
	importBundle.Flags().StringArrayVar(&approved, "approve", nil, "GitLab mapping repository ID to apply; repeat as needed")
	importBundle.Run = func(cmd *cobra.Command, args []string) {
		id := dispatch.effectiveRequestID()
		if *yes != (expected != "") {
			dispatch.write(application.Failure(id, "USER_SELECTION_REQUIRED", "Use --yes and --expect-review together to apply the bundle stage."))
			return
		}
		raw, err := readWorkspaceTransferFile(args[0])
		if err != nil {
			dispatch.write(application.Failure(id, "IO_FAILED", "Provide a readable workspace bundle of at most 8 MiB."))
			return
		}
		dispatch.write(dispatch.app.ImportWorkspaceBundle(cmd.Context(), id, raw, phase, expected, approved, heads))
	}
	group.AddCommand(export, importBundle)
}
