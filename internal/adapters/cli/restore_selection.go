package cli

import (
	"github.com/spf13/cobra"

	"warigari/internal/application"
)

func addRestoreSelectionCommand(group *cobra.Command, dispatch commandDispatcher, yes *bool) {
	var revision string
	var selected []string
	var clearSelection bool
	command := &cobra.Command{Use: "restore-selection", Short: "Read or replace the workspace's device-local restore selection", Args: cobra.NoArgs}
	command.Flags().StringVar(&revision, "expect-revision", "", "Revision from the read. Use --expect-revision= for an unsaved selection.")
	command.Flags().StringArrayVar(&selected, "repository", nil, "Keep this repository ID; repeat to specify the complete selection")
	command.Flags().BoolVar(&clearSelection, "clear", false, "Explicitly clear all saved repositories")
	command.MarkFlagsMutuallyExclusive("clear", "repository")
	command.Run = func(cmd *cobra.Command, _ []string) {
		id := dispatch.effectiveRequestID()
		workspace := *dispatch.workspace
		if workspace == "" {
			dispatch.write(application.Failure(id, "USER_SELECTION_REQUIRED", "Select the workspace with --workspace."))
			return
		}
		var compare *string
		if clearSelection || len(selected) > 0 || cmd.Flags().Changed("expect-revision") || *yes {
			if !*yes || !cmd.Flags().Changed("expect-revision") || (!clearSelection && len(selected) == 0) {
				dispatch.write(application.Failure(id, "USER_SELECTION_REQUIRED", "Use --yes and --expect-revision with either repository IDs or --clear."))
				return
			}
			compare = &revision
		}
		dispatch.write(dispatch.app.RestoreProjects(cmd.Context(), id, workspace, compare, selected))
	}
	group.AddCommand(command)
}

func addRestoreReviewCommand(group *cobra.Command, dispatch commandDispatcher) {
	var revision string
	var repositories []string
	cmd := &cobra.Command{Use: "restore-review", Short: "Preview local checkout candidates and clone groups without saving plans", Args: cobra.NoArgs}
	cmd.Flags().StringVar(&revision, "selection-revision", "", "Revision from workspace restore-selection")
	cmd.Flags().StringArrayVar(&repositories, "repository", nil, "Explicit repository ID; repeat to review multiple projects")
	cmd.MarkFlagsMutuallyExclusive("selection-revision", "repository")
	cmd.MarkFlagsOneRequired("selection-revision", "repository")
	cmd.Run = func(cmd *cobra.Command, _ []string) {
		args := map[string]any{}
		if cmd.Flags().Changed("selection-revision") {
			args["selectionRevision"] = revision
		} else {
			args["repositoryIds"] = repositories
		}
		dispatch.run(cmd, "workspace.restore-review", "execute", args)
	}
	group.AddCommand(cmd)
}
