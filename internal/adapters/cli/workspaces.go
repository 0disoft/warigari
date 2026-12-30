package cli

import (
	"github.com/spf13/cobra"
	"warigari/internal/application"
)

func addWorkspaceCommands(root *cobra.Command, dispatch commandDispatcher, yes *bool) {
	run := func(cmd *cobra.Command, command, mode string, arguments map[string]any, confirm bool) {
		if confirm && mode == "execute" && !*yes {
			dispatch.write(application.Failure(dispatch.effectiveRequestID(), "USER_SELECTION_REQUIRED", "Review with --plan or --dry-run, or explicitly confirm this metadata change with --yes."))
			return
		}
		dispatch.run(cmd, command, mode, arguments)
	}
	group := &cobra.Command{Use: "workspace", Short: "Configure workspaces and their device-local roots"}
	group.AddCommand(&cobra.Command{Use: "update-scope", Short: "Inspect local checkout coverage and Git holds without fetching", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) {
		dispatch.run(cmd, "workspace.update-scope", "execute", map[string]any{})
	}})
	group.AddCommand(&cobra.Command{Use: "exclusions", Short: "List this device's excluded projects and policy revision", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) {
		dispatch.run(cmd, "workspace.exclusions", "execute", map[string]any{})
	}})
	var undo bool
	var policyRevision string
	exclude := &cobra.Command{Use: "exclude REPOSITORY_ID", Short: "Skip an unlinked repository on this device without changing shared files", Args: cobra.ExactArgs(1), Run: func(cmd *cobra.Command, args []string) {
		dispatch.run(cmd, "workspace.exclude", "execute", map[string]any{"repositoryId": args[0], "excluded": !undo, "expectedRevision": policyRevision})
	}}
	exclude.Flags().BoolVar(&undo, "undo", false, "Return to pending without cloning")
	exclude.Flags().StringVar(&policyRevision, "expect-revision", "", "Revision from workspace exclusions")
	_ = exclude.MarkFlagRequired("expect-revision")
	group.AddCommand(exclude)
	addEnvironmentCommands(root, dispatch, yes)
	addTransferCommands(root, dispatch, yes)
	addSetupCommands(root, dispatch, yes)
	var privateHost, privateReview string
	private := &cobra.Command{Use: "private-checkout URL DESTINATION", Short: "Review an HTTPS Git HEAD and clone locally without sharing server details", Args: cobra.ExactArgs(2), Run: func(cmd *cobra.Command, args []string) {
		dispatch.write(dispatch.app.PrivateCheckout(cmd.Context(), dispatch.effectiveRequestID(), privateHost, args[0], args[1], privateReview, *yes))
	}}
	private.Flags().StringVar(&privateHost, "host", "", "Exact approved Git hostname")
	private.Flags().StringVar(&privateReview, "review", "", "Digest from the access preview")
	root.AddCommand(private)
	var inspect, locations bool
	var ids, names []string
	health := &cobra.Command{Use: "health", Short: "Summarize recorded workspace state or explicitly inspect selected checkouts", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) {
		args := map[string]any{"inspect": inspect}
		if locations {
			args["locations"] = true
		}
		if len(ids) > 0 {
			args["repositoryIds"] = ids
		}
		if len(names) > 0 {
			args["credentialNames"] = names
		}
		dispatch.run(cmd, "workspace.health", "execute", args)
	}}
	health.Flags().BoolVar(&locations, "locations", false, "Compare local checkouts and recorded paths without fetching or changing files")
	health.Flags().BoolVar(&inspect, "inspect", false, "Inspect local checkouts, restore options and tool versions")
	health.Flags().StringArrayVar(&ids, "repo", nil, "Limit to a repository ID (repeatable)")
	health.Flags().StringArrayVar(&names, "credential", nil, "Check a required vault entry name with --inspect (repeatable)")
	group.AddCommand(health)
	var checkUpdate, planUpdate, latestUpdate bool
	var updateConcurrency int
	var applyUpdate, reportUpdate, retryUpdate, replan string
	update := &cobra.Command{Use: "update", Short: "Check app and catalog, fetch for review, or apply reviewed fast-forwards", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) {
		args := map[string]any{"action": "check"}
		switch {
		case cmd.Flags().Changed("replan-remaining"):
			args["action"], args["planId"] = "replan-remaining", replan
		case cmd.Flags().Changed("retry-failed"):
			args["action"], args["planId"] = "retry-failed", retryUpdate
		case latestUpdate:
			args["action"] = "latest"
		case planUpdate:
			args["action"] = "plan"
		case cmd.Flags().Changed("apply"):
			if !*yes {
				dispatch.write(application.Failure(dispatch.effectiveRequestID(), "USER_SELECTION_REQUIRED", "Review the update and confirm --apply PLAN_ID with --yes."))
				return
			}
			args["action"], args["planId"] = "apply", applyUpdate
		case cmd.Flags().Changed("report"):
			args["action"], args["planId"] = "report", reportUpdate
		}
		if cmd.Flags().Changed("concurrency") {
			args["concurrency"] = updateConcurrency
		}
		dispatch.run(cmd, "workspace.update", "execute", args)
	}}
	update.Flags().IntVar(&updateConcurrency, "concurrency", 4, "Maximum parallel repositories for check or plan (1–16). Apply uses the reviewed limit")
	update.Flags().BoolVar(&checkUpdate, "check", false, "Check app and catalog online and inspect local Git state without fetching")
	update.Flags().BoolVar(&planUpdate, "plan", false, "Fetch tracked branches and save a fast-forward review")
	update.Flags().StringVar(&applyUpdate, "apply", "", "Apply the reviewed update ID with --yes")
	update.Flags().StringVar(&reportUpdate, "report", "", "Read a saved workspace update ID")
	update.Flags().BoolVar(&latestUpdate, "latest", false, "Read the most recently saved report in this workspace")
	update.Flags().StringVar(&retryUpdate, "retry-failed", "", "Fetch only failed projects from a completed update for a new review")
	update.Flags().StringVar(&replan, "replan-remaining", "", "Retire the previous approval and fetch only unstarted projects for review")
	update.MarkFlagsMutuallyExclusive("replan-remaining", "check", "plan", "apply", "report", "latest", "retry-failed")
	group.AddCommand(update)
	var begin, fetch, flowCoverage, pageCoverage, includeReview bool
	var resumeID, flowReview, flowPlan string
	var parallel int
	flow := &cobra.Command{Use: "update-flow", Short: "Inspect a device-local update, capture targets or explicitly replan a reviewed selection", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) {
		args := map[string]any{"action": "inspect"}
		if includeReview {
			args["includeReview"] = true
		}
		if flowCoverage {
			args["includeCoverage"] = true
		}
		switch {
		case begin:
			args["action"] = "start"
			args["fetch"] = fetch
			args["concurrency"] = parallel
		case cmd.Flags().Changed("resume"):
			args["action"] = "resume"
			args["intentId"] = resumeID
			args["review"] = flowReview
		case cmd.Flags().Changed("report"):
			args["action"] = "report"
			args["planId"] = flowPlan
		}
		if (!begin && (fetch || cmd.Flags().Changed("concurrency"))) || (resumeID == "") != (flowReview == "") {
			dispatch.write(application.Failure(dispatch.effectiveRequestID(), "INVALID_ARGUMENT", "Use --fetch and --concurrency with --start. Resume requires --resume and --review."))
			return
		}
		dispatch.run(cmd, "workspace.update-flow", "execute", args)
	}}
	flow.Flags().BoolVar(&includeReview, "include-review", false, "Inspect review reasons and pending checkout evidence")
	flow.Flags().BoolVar(&flowCoverage, "include-coverage", false, "Include remote verification totals for the original selection")
	flow.Flags().BoolVar(&begin, "start", false, "Save the original selection without running Git")
	flow.Flags().BoolVar(&fetch, "fetch", false, "Request a fetch preview when explicitly resumed")
	flow.Flags().IntVar(&parallel, "concurrency", 4, "Maximum parallel repositories for the saved selection")
	flow.Flags().StringVar(&resumeID, "resume", "", "Intent ID to recheck or fetch for fresh review")
	flow.Flags().StringVar(&flowReview, "review", "", "Current review digest for the original targets")
	flow.Flags().StringVar(&flowPlan, "report", "", "Evidence for a saved plan ID")
	flow.MarkFlagsMutuallyExclusive("start", "resume", "report")
	group.AddCommand(flow)
	var reportID, reportState, reportRevision string
	var reportPage int
	var includeFlow bool
	pages := &cobra.Command{Use: "update-page", Short: "Read a page of the latest or specified saved update", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) {
		args := map[string]any{"page": reportPage}
		if pageCoverage {
			args["includeCoverage"] = true
		}
		if includeFlow {
			args["includeFlow"] = true
		}
		for key, value := range map[string]string{"planId": reportID, "state": reportState, "revision": reportRevision} {
			if value != "" {
				args[key] = value
			}
		}
		dispatch.run(cmd, "workspace.update-page", "execute", args)
	}}
	pages.Flags().BoolVar(&pageCoverage, "include-coverage", false, "Include remote verification totals for the original selection")
	pages.Flags().BoolVar(&includeFlow, "include-flow", false, "Include verification evidence for the visible projects")
	pages.Flags().IntVar(&reportPage, "page", 1, "Page number, with 12 projects per page")
	pages.Flags().StringVar(&reportID, "report", "", "Saved plan ID (defaults to latest)")
	pages.Flags().StringVar(&reportState, "state", "", "Filter by project state")
	pages.Flags().StringVar(&reportRevision, "revision", "", "Reset paging if this report revision changed")
	group.AddCommand(pages)
	addProjectTreeCommand(group, dispatch)
	group.AddCommand(&cobra.Command{Use: "list", Short: "List configured workspaces without initializing storage", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) { run(cmd, "workspace.list", "execute", map[string]any{}, false) }})
	for _, name := range []string{"create", "select", "set-root"} {
		var path, label string
		var plan, dry, reconcile bool
		cmd := &cobra.Command{Use: name, Short: map[string]string{"create": "Create a workspace; the first becomes the default", "select": "Select the explicit --workspace on this device", "set-root": "Reassociate the explicit --workspace without moving project files"}[name], Args: cobra.NoArgs}
		cmd.Flags().BoolVar(&plan, "plan", false, "Save a reviewable metadata plan without applying it")
		cmd.Flags().BoolVar(&dry, "dry-run", false, "Preview without writing plans or initializing storage")
		cmd.MarkFlagsMutuallyExclusive("plan", "dry-run")
		if name != "select" {
			cmd.Flags().StringVar(&path, "root", "", "Existing absolute directory to use as the local root")
			_ = cmd.MarkFlagRequired("root")
		}
		if name == "set-root" {
			cmd.Flags().BoolVar(&reconcile, "reconcile-bindings", false, "Verify the same bound directories at the new root without moving files")
		}
		if name == "create" {
			cmd.Flags().StringVar(&label, "name", "Default", "Workspace display name")
		}
		cmd.Run = func(cmd *cobra.Command, _ []string) {
			mode := "execute"
			if plan {
				mode = "plan"
			}
			if dry {
				mode = "dry-run"
			}
			args := map[string]any{}
			if name != "select" {
				args["root"] = normalizeInteractiveRoot(path, dispatch.interactive())
			}
			if name == "create" {
				args["name"] = label
			}
			if name == "set-root" && reconcile {
				args["reconcileBindings"] = true
			}
			run(cmd, "workspace."+name, mode, args, true)
		}
		group.AddCommand(cmd)
	}
	addWorkspaceTransferCommands(group, dispatch, yes)
	addWorkspaceBundleCommands(group, dispatch, yes)
	addGitLabTransferCommands(group, dispatch, yes)
	addRestoreSelectionCommand(group, dispatch, yes)
	addReadinessCommand(group, dispatch)
	addRehearsalCommand(group, dispatch)
	addRestoreReviewCommand(group, dispatch)
	group.AddCommand(&cobra.Command{Use: "activity", Short: "Read cached Git observations for linked projects", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) {
		dispatch.run(cmd, "workspace.activity", "execute", map[string]any{})
	}})
	addRestoreManifestCommands(group, dispatch)
	addReposCommands(group, dispatch, yes)
	addRestoreProgressCommands(group, dispatch, yes)
	root.AddCommand(group)
	plans := &cobra.Command{Use: "plan", Short: "Review and apply saved workspace plans"}
	plans.AddCommand(&cobra.Command{Use: "list", Short: "List saved plans and their states", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) { run(cmd, "plan.list", "execute", map[string]any{}, false) }})
	for _, name := range []string{"show", "apply", "cancel"} {
		plans.AddCommand(&cobra.Command{Use: name + " PLAN_ID", Short: map[string]string{"show": "Review a saved plan", "apply": "Explicitly apply a ready plan after checking revisions", "cancel": "Cancel an unapplied plan"}[name], Args: cobra.ExactArgs(1), Run: func(cmd *cobra.Command, args []string) {
			run(cmd, "plan."+name, "execute", map[string]any{"planId": args[0]}, false)
		}})
	}
	root.AddCommand(plans)
	store := &cobra.Command{Use: "storage", Short: "Inspect and explicitly recover private metadata"}
	storeShorts := map[string]string{
		"status":  "Inspect private metadata store health and revision status",
		"backups": "List saved private metadata snapshot backups",
	}
	for _, name := range []string{"status", "backups"} {
		store.AddCommand(&cobra.Command{Use: name, Short: storeShorts[name], Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) { run(cmd, "storage."+name, "execute", map[string]any{}, false) }})
	}
	var backup, expected string
	var missing, dry bool
	restore := &cobra.Command{Use: "restore", Short: "Preview or confirm restoration of a private metadata backup", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) {
		args := map[string]any{"backupId": backup}
		if cmd.Flags().Changed("expect-digest") {
			args["expectedCurrentDigest"] = expected
		}
		if missing {
			args["expectedCurrentDigest"] = nil
		}
		mode := "execute"
		if dry {
			mode = "dry-run"
		}
		run(cmd, "storage.restore", mode, args, true)
	}}
	restore.Flags().StringVar(&backup, "backup", "", "Snapshot backup ID from storage backups")
	_ = restore.MarkFlagRequired("backup")
	restore.Flags().StringVar(&expected, "expect-digest", "", "Exact currentDigest from a recovery preview")
	restore.Flags().BoolVar(&missing, "expect-missing", false, "Confirm that the current snapshot is absent")
	restore.MarkFlagsMutuallyExclusive("expect-digest", "expect-missing")
	restore.Flags().BoolVar(&dry, "dry-run", false, "Inspect backup and current byte digest without restoring")
	store.AddCommand(restore)
	root.AddCommand(store)
}
