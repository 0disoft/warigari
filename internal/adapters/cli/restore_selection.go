package cli

import (
	"github.com/spf13/cobra"

	"warigari/internal/application"
	"warigari/internal/domain"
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
	addRestoreObservation(group, dispatch, "restore-review", "Preview local checkout candidates and clone groups without saving plans")
	addRestoreObservation(group, dispatch, "restore-next", "Show the next restore action for each reviewed project")
	addRestoreObservation(group, dispatch, "restore-overview", "Review restore placement states, evidence, and next actions")
	var plan string
	outcome := &cobra.Command{Use: "restore-outcome", Short: "Verify the latest or specified clone against local workspace bindings", Args: cobra.NoArgs}
	outcome.Flags().StringVar(&plan, "plan", "", "Reviewed clone plan ID (defaults to the latest clone in this workspace)")
	outcome.Run = func(cmd *cobra.Command, _ []string) {
		args := map[string]any{}
		if plan != "" {
			args["planId"] = plan
		}
		dispatch.run(cmd, "workspace.restore-outcome", "execute", args)
	}
	group.AddCommand(outcome)
}

func addRestoreObservation(group *cobra.Command, dispatch commandDispatcher, name, description string) {
	var revision string
	var repositories []string
	var manifest string
	var preferredOnly, heads bool
	cmd := &cobra.Command{Use: name, Short: description, Args: cobra.NoArgs}
	cmd.Flags().StringVar(&revision, "selection-revision", "", "Revision from workspace restore-selection")
	cmd.Flags().StringArrayVar(&repositories, "repository", nil, "Explicit repository ID; repeat to review multiple projects")
	flags := []string{"selection-revision", "repository"}
	if name != "restore-review" {
		cmd.Flags().StringVar(&manifest, "manifest", "", "Review the pins from a restore manifest")
		cmd.Flags().BoolVar(&preferredOnly, "preferred-only", false, "Check desired and previously bound paths without searching the workspace")
		cmd.MarkFlagsMutuallyExclusive("manifest", "preferred-only")
		flags = append(flags, "manifest")
	}
	if name == "restore-overview" {
		cmd.Flags().BoolVar(&heads, "include-checkout-heads", false, "Include observed commits for multiple matching checkouts")
	}
	cmd.MarkFlagsMutuallyExclusive(flags...)
	cmd.MarkFlagsOneRequired(flags...)
	cmd.Run = func(cmd *cobra.Command, _ []string) {
		args := map[string]any{}
		if cmd.Flags().Changed("selection-revision") {
			args["selectionRevision"] = revision
		} else if cmd.Flags().Changed("manifest") {
			raw, err := readWorkspaceTransferFile(manifest)
			if err != nil {
				dispatch.write(application.Failure(dispatch.effectiveRequestID(), "IO_FAILED", "Choose a readable restore manifest file of at most 8 MiB."))
				return
			}
			document, err := domain.Parse(raw)
			if err != nil {
				dispatch.write(application.Failure(dispatch.effectiveRequestID(), "SCHEMA_INVALID", "Choose a versioned restore manifest."))
				return
			}
			args["manifest"] = document
		} else {
			args["repositoryIds"] = repositories
		}
		if heads {
			args["includeCheckoutHeads"] = true
		}
		if preferredOnly {
			args["preferredOnly"] = true
		}
		dispatch.run(cmd, "workspace."+name, "execute", args)
	}
	group.AddCommand(cmd)
}

func addRestoreProgressCommands(group *cobra.Command, dispatch commandDispatcher, yes *bool) {
	var revision string
	progress := &cobra.Command{Use: "restore-progress", Short: "Read recorded approvals and observed restore outcomes", Args: cobra.NoArgs}
	progress.Flags().StringVar(&revision, "selection-revision", "", "Read this previous selection revision instead of the current selection")
	progress.Run = func(cmd *cobra.Command, _ []string) {
		args := map[string]any{}
		if revision != "" {
			args["selectionRevision"] = revision
		}
		dispatch.run(cmd, "workspace.restore-progress", "execute", args)
	}
	group.AddCommand(progress)

	var approved string
	var restoreJob, waitForRestore bool
	apply := &cobra.Command{Use: "restore-apply PLAN_ID", Short: "Apply a reviewed bind or clone plan and record progress", Args: cobra.ExactArgs(1)}
	apply.Flags().StringVar(&approved, "selection-revision", "", "Revision from the saved restore review")
	apply.Flags().BoolVar(&restoreJob, "job", false, "Submit the reviewed restore as a durable job")
	apply.Flags().BoolVar(&waitForRestore, "wait", false, "Execute the approved job and return its final outcome")
	_ = apply.MarkFlagRequired("selection-revision")
	apply.Run = func(cmd *cobra.Command, values []string) {
		if !*yes {
			dispatch.write(application.Failure(dispatch.effectiveRequestID(), "USER_SELECTION_REQUIRED", "Review the restore plan, then confirm it with --yes."))
			return
		}
		args := map[string]any{"planId": values[0], "selectionRevision": approved}
		if waitForRestore && !restoreJob {
			dispatch.write(application.Failure(dispatch.effectiveRequestID(), "INVALID_ARGUMENT", "Use --wait together with --job."))
			return
		}
		if restoreJob {
			dispatch.submitWorkspaceJob(cmd.Context(), "workspace.restore-apply", args, waitForRestore)
			return
		}
		dispatch.run(cmd, "workspace.restore-apply", "execute", args)
	}
	group.AddCommand(apply)
}
