package cli

import (
	"strings"

	"github.com/spf13/cobra"

	"warigari/internal/application"
	"warigari/internal/domain"
)

func addRestoreProfileCommands(root *cobra.Command, dispatch commandDispatcher, yes *bool) {
	group := &cobra.Command{Use: "profile", Short: "Share and restore pinned checkouts across workspaces"}
	group.AddCommand(&cobra.Command{Use: "list", Short: "List shared restore profiles and their revisions", Args: cobra.NoArgs,
		Run: func(cmd *cobra.Command, _ []string) { dispatch.run(cmd, "profile.list", "execute", map[string]any{}) }})
	group.AddCommand(&cobra.Command{Use: "review PROFILE_ID", Short: "Review reuse, binding, clones, and conflicts on this device", Args: cobra.ExactArgs(1),
		Run: func(cmd *cobra.Command, ids []string) {
			dispatch.run(cmd, "profile.review", "execute", map[string]any{"profileId": ids[0]})
		}})
	group.AddCommand(&cobra.Command{Use: "restore-overview PROFILE_ID", Short: "Review profile placement states, evidence, and next actions", Args: cobra.ExactArgs(1),
		Run: func(cmd *cobra.Command, ids []string) {
			dispatch.run(cmd, "profile.restore-overview", "execute", map[string]any{"profileId": ids[0]})
		}})
	group.AddCommand(&cobra.Command{Use: "progress JOB_ID|PROFILE_ID", Short: "Read progress for a job or the latest run of a profile", Args: cobra.ExactArgs(1),
		Run: func(cmd *cobra.Command, ids []string) {
			key := "jobId"
			if strings.HasPrefix(ids[0], "prf_") {
				key = "profileId"
			}
			dispatch.run(cmd, "profile.progress", "execute", map[string]any{key: ids[0]})
		}})
	var approved string
	var networkLimit int
	var wait bool
	apply := &cobra.Command{Use: "apply PROFILE_ID", Short: "Submit a reviewed profile as an approved job", Args: cobra.ExactArgs(1)}
	apply.Flags().IntVar(&networkLimit, "network-limit", 2, "Maximum simultaneous source downloads (1-8)")
	apply.Flags().StringVar(&approved, "review", "", "Digest from profile review")
	apply.Flags().BoolVar(&wait, "wait", false, "Start the accepted job and return its result")
	_ = apply.MarkFlagRequired("review")
	apply.Run = func(cmd *cobra.Command, ids []string) {
		if !*yes {
			dispatch.write(application.Failure(dispatch.effectiveRequestID(), "USER_SELECTION_REQUIRED", "Pass --yes to confirm the reviewed restore profile."))
			return
		}
		dispatch.submitJob(cmd.Context(), application.JobIntent{Command: "profile.apply",
			Arguments: map[string]any{"profileId": ids[0], "review": approved, "networkLimit": networkLimit}}, wait)
	}
	group.AddCommand(apply)

	var name, file, id, expected, rollback string
	var fromSaved, appendPins bool
	save := &cobra.Command{Use: "save", Short: "Preview or save a versioned profile from pins, a transfer file, or a saved selection", Args: cobra.NoArgs}
	save.Flags().StringVar(&name, "name", "", "Name of the shared restore profile")
	save.Flags().StringVar(&id, "profile", "", "ID of the profile to update")
	save.Flags().StringVar(&file, "file", "", "JSON placement array, restore manifest, or workspace bundle")
	save.Flags().BoolVar(&fromSaved, "saved-selection", false, "Capture the checkout commits of the current device's saved workspace selection")
	save.Flags().BoolVar(&appendPins, "append", false, "Keep existing placements when adding new pins")
	save.Flags().StringVar(&rollback, "rollback", "", "Append the contents of a previous profile revision")
	save.Flags().StringVar(&expected, "expect-review", "", "Execute the exact preview returned by this command")
	save.MarkFlagsMutuallyExclusive("file", "saved-selection", "rollback")
	save.Run = func(cmd *cobra.Command, _ []string) {
		if (expected != "") != *yes {
			dispatch.write(application.Failure(dispatch.effectiveRequestID(), "USER_SELECTION_REQUIRED", "Pass --expect-review and --yes together to save the change."))
			return
		}
		args := map[string]any{}
		for key, value := range map[string]string{"name": name, "profileId": id, "rollback": rollback, "workspace": *dispatch.workspace, "review": expected} {
			if value != "" {
				args[key] = value
			}
		}
		if appendPins {
			args["append"] = true
		}
		if fromSaved {
			args["savedSelection"] = true
		}
		if file != "" {
			raw, err := readWorkspaceTransferFile(file)
			if err != nil {
				dispatch.write(application.Failure(dispatch.effectiveRequestID(), "IO_FAILED", "Choose a readable profile input file of at most 8 MiB."))
				return
			}
			value, err := domain.Parse(raw)
			if err != nil {
				dispatch.write(application.Failure(dispatch.effectiveRequestID(), "SCHEMA_INVALID", "Choose a valid JSON placement array, manifest, or bundle."))
				return
			}
			switch fields := value.(type) {
			case []any:
				args["entries"] = fields
			case map[string]any:
				if fields["format"] == "warigari.workspace-bundle" {
					args["bundle"] = fields
				} else {
					args["manifest"] = fields
				}
			default:
				dispatch.write(application.Failure(dispatch.effectiveRequestID(), "SCHEMA_INVALID", "Choose a JSON placement array, manifest, or bundle."))
				return
			}
		}
		mode := "plan"
		if expected != "" {
			mode = "execute"
		}
		// The workspace flag on imports identifies their source, not the global command's scope.
		writeProfileCommand(cmd, dispatch, "profile.save", mode, args)
	}
	group.AddCommand(save)
	root.AddCommand(group)
	sessions := &cobra.Command{Use: "session", Short: "Share verified work sessions across devices"}
	sessions.AddCommand(&cobra.Command{Use: "workspace PROFILE_ID OUTPUT.code-workspace", Short: "Export verified local profile folders to a new editor workspace", Args: cobra.ExactArgs(2), Run: func(cmd *cobra.Command, args []string) {
		dispatch.write(dispatch.app.EditorWorkspace(cmd.Context(), dispatch.effectiveRequestID(), args[0], args[1]))
	}})
	sessions.AddCommand(&cobra.Command{Use: "list", Short: "Show saved sessions and branch labels", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) {
		dispatch.run(cmd, "session.list", "execute", map[string]any{})
	}})
	var revision, setupID string
	compare := &cobra.Command{Use: "compare PROFILE_ID", Short: "Compare saved pins with local checkouts without fetching", Args: cobra.ExactArgs(1), Run: func(cmd *cobra.Command, ids []string) {
		args := map[string]any{"profileId": ids[0], "compare": true}
		if revision != "" {
			args["profileRevision"] = revision
		}
		if setupID != "" {
			args["setupId"] = setupID
		}
		dispatch.run(cmd, "profile.restore-overview", "execute", args)
	}}
	compare.Flags().StringVar(&revision, "revision", "", "Require this exact profile revision")
	compare.Flags().StringVar(&setupID, "setup", "", "Match a recorded setup batch")
	sessions.AddCommand(compare)
	sessions.AddCommand(&cobra.Command{Use: "review PROFILE_ID", Short: "Review session checkouts before resuming", Args: cobra.ExactArgs(1), Run: func(cmd *cobra.Command, args []string) {
		dispatch.run(cmd, "profile.restore-overview", "execute", map[string]any{"profileId": args[0]})
	}})
	resume := &cobra.Command{Use: "resume PROFILE_ID", Short: "Restore the reviewed session as a pinned profile", Args: cobra.ExactArgs(1), Run: apply.Run}
	resume.Flags().IntVar(&networkLimit, "network-limit", 2, "Maximum simultaneous source downloads (1-8)")
	resume.Flags().StringVar(&approved, "review", "", "Digest from session review")
	resume.Flags().BoolVar(&wait, "wait", false, "Run the approved job and wait")
	_ = resume.MarkFlagRequired("review")
	sessions.AddCommand(resume)
	var batchID string
	var selected []string
	var transport string
	capture := &cobra.Command{Use: "save", Short: "Preview or confirm a session for linked projects", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) {
		if (expected != "") != *yes {
			dispatch.write(application.Failure(dispatch.effectiveRequestID(), "USER_SELECTION_REQUIRED", "Confirm with --expect-review and --yes together."))
			return
		}
		args := map[string]any{"name": name, "transport": transport}
		if batchID != "" {
			args["batchId"] = batchID
		}
		if id != "" {
			args["profileId"] = id
		}
		if len(selected) > 0 {
			args["repositoryIds"] = selected
		}
		mode := "plan"
		if expected != "" {
			args["review"] = expected
			mode = "execute"
		}
		dispatch.run(cmd, "session.save", mode, args)
	}}
	capture.Flags().StringVar(&batchID, "batch", "", "Batch ID from workspace handoff-check --groups")
	capture.Flags().StringVar(&name, "name", "", "Session name")
	_ = capture.MarkFlagRequired("name")
	capture.Flags().StringVar(&id, "profile", "", "Append a revision to this profile")
	capture.Flags().StringVar(&expected, "expect-review", "", "Confirm the exact session preview")
	capture.Flags().StringArrayVar(&selected, "repo", nil, "Select a repository ID (repeatable)")
	capture.Flags().StringVar(&transport, "transport", "https", "Git transport (https or ssh)")
	sessions.AddCommand(capture)
	root.AddCommand(sessions)
}

func writeProfileCommand(cmd *cobra.Command, dispatch commandDispatcher, command, mode string, args map[string]any) {
	if dispatch.lastCommand != nil {
		*dispatch.lastCommand = command
	}
	dispatch.write(dispatch.app.Dispatch(cmd.Context(), application.Request{APIVersion: 1, RequestID: dispatch.effectiveRequestID(),
		Command: command, Mode: mode, Arguments: args}))
}
