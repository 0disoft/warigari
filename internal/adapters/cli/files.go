package cli

import (
	"github.com/spf13/cobra"
	"warigari/internal/application"
)

func addFileCommands(root *cobra.Command, dispatch commandDispatcher, yes, nonInteractive *bool) {
	groupShorts := map[string]string{
		"category":  "List and organize project categories",
		"repo":      "List, organize, and run Git operations on repositories",
		"operation": "Inspect, resume, retry, or cancel recorded operations",
		"trash":     "Inspect and restore quarantined folders",
	}
	group := func(name string) *cobra.Command {
		for _, cmd := range root.Commands() {
			if cmd.Name() == name {
				return cmd
			}
		}
		cmd := &cobra.Command{Use: name, Short: groupShorts[name]}
		root.AddCommand(cmd)
		return cmd
	}
	parent := func(value string) any {
		if value == "root" || value == "" {
			return nil
		}
		return value
	}
	var checkoutPlan, checkoutDry, checkoutRisk, checkoutPermanent bool
	removeCheckout := &cobra.Command{
		Use:   "remove-checkout REPOSITORY_ID",
		Short: "Move a local checkout to recovery and keep its catalog entry",
		Args:  cobra.ExactArgs(1),
		Run: func(cmd *cobra.Command, values []string) {
			mode := "execute"
			switch {
			case checkoutPlan:
				mode = "plan"
			case checkoutDry:
				mode = "dry-run"
			case !*yes:
				dispatch.write(application.Failure(application.ID("req"), "USER_SELECTION_REQUIRED", "Review with --plan, or explicitly confirm this change with --yes."))
				return
			}
			dispatch.run(cmd, "repo.remove-checkout", mode, map[string]any{
				"repositoryId": values[0], "acknowledgeRisk": checkoutRisk, "permanent": checkoutPermanent,
			})
		},
	}
	removeCheckout.Flags().BoolVar(&checkoutPlan, "plan", false, "Save a removal plan")
	removeCheckout.Flags().BoolVar(&checkoutDry, "dry-run", false, "Preview without saving a plan")
	removeCheckout.Flags().BoolVar(&checkoutRisk, "acknowledge-risk", false, "Explicitly acknowledge unknown Git status")
	removeCheckout.Flags().BoolVar(&checkoutPermanent, "permanent", false, "Permanently delete the checkout and its local files")
	removeCheckout.MarkFlagsMutuallyExclusive("plan", "dry-run")
	group("repo").AddCommand(removeCheckout)
	addGitLabCommands(group("repo"), dispatch, yes)
	for _, kind := range []string{"category", "repo"} {
		g := group(kind)
		g.AddCommand(&cobra.Command{Use: "list", Short: "List desired and actual placements with stable IDs", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) { dispatch.run(cmd, kind+".list", "execute", map[string]any{}) }})
		for _, verb := range []string{"add", "rename", "move", "edit", "remove", "bind"} {
			if kind == "category" && verb == "bind" {
				continue
			}
			var name, placement, relative, description, metadataBackup string
			var expectedIdentity, expectedCommit, expectedRemote string
			var tags []string
			var plan, dry, keep, quarantine, risk, clearTags, unplacedOnly bool
			repoEdit := kind == "repo" && verb == "edit"
			repoMetadata := repoEdit || (kind == "repo" && verb == "add")
			use := verb
			if verb != "add" {
				use += " ENTITY_ID"
			}
			command := &cobra.Command{Use: use, Short: "Plan a guarded local classification change", Args: cobra.NoArgs}
			if verb != "add" {
				command.Args = cobra.ExactArgs(1)
			}
			command.Flags().BoolVar(&plan, "plan", false, "Save a plan without changing project folders")
			command.Flags().BoolVar(&dry, "dry-run", false, "Preview without saving a plan")
			command.MarkFlagsMutuallyExclusive("plan", "dry-run")
			if verb == "add" || verb == "rename" || verb == "edit" {
				command.Flags().StringVar(&name, "name", "", "Portable directory name")
				if !repoMetadata {
					_ = command.MarkFlagRequired("name")
				}
			}
			if verb == "add" || verb == "move" || verb == "edit" {
				flag := "parent"
				if kind == "repo" {
					flag = "category"
				}
				command.Flags().StringVar(&placement, flag, "root", "Category ID or root")
				if verb != "add" && !repoEdit {
					_ = command.MarkFlagRequired(flag)
				}
			}
			if repoMetadata {
				command.Flags().StringArrayVar(&tags, "tag", nil, "Project tag; repeat to replace the tag list")
				command.Flags().StringVar(&description, "description", "", "One-line project description; use an empty string to clear it")
				if repoEdit {
					command.Flags().StringVar(&metadataBackup, "metadata-backup", "", "Preview restoring only tags and description from a local backup")
					command.Flags().BoolVar(&unplacedOnly, "unplaced-only", false, "Change the planned placement of an unbound repository without moving files")
					command.Flags().BoolVar(&clearTags, "clear-tags", false, "Remove all project tags")
					command.MarkFlagsMutuallyExclusive("tag", "clear-tags")
				}
			}
			if verb == "bind" {
				command.Flags().StringVar(&expectedIdentity, "expect-directory-identity", "", "Require the native directory identity from discovery")
				command.Flags().StringVar(&expectedCommit, "expect-commit", "", "Require this exact commit without changing HEAD")
				command.Flags().StringVar(&expectedRemote, "expect-remote", "", "Canonical remote identity from the restore file")
			}
			if verb == "bind" || (kind == "repo" && verb == "add") {
				command.Flags().StringVar(&relative, "path", "", "Existing repository path relative to the workspace root")
				_ = command.MarkFlagRequired("path")
			}
			if verb == "remove" {
				command.Flags().BoolVar(&keep, "keep-files", false, "Remove catalog entries while leaving folders in place")
				command.Flags().BoolVar(&quarantine, "quarantine", false, "Move selected local folders into recoverable quarantine")
				command.MarkFlagsMutuallyExclusive("keep-files", "quarantine")
				command.Flags().BoolVar(&risk, "acknowledge-risk", false, "Explicitly acknowledge unknown/risky Git status for quarantine")
			}
			command.Run = func(cmd *cobra.Command, values []string) {
				mode := "execute"
				if plan {
					mode = "plan"
				}
				if dry {
					mode = "dry-run"
				}
				args := map[string]any{}
				if verb != "add" {
					key := "categoryId"
					if kind == "repo" {
						key = "repositoryId"
					}
					args[key] = values[0]
				}
				if verb == "add" || verb == "rename" || verb == "edit" {
					if name != "" || (repoEdit && cmd.Flags().Changed("name")) {
						key := "name"
						if kind == "repo" {
							key = "directoryName"
						}
						args[key] = name
					}
				}
				if verb == "add" || verb == "move" || (verb == "edit" && (!repoEdit || cmd.Flags().Changed("category"))) {
					key := "parentId"
					if kind == "repo" {
						key = "categoryId"
					}
					args[key] = parent(placement)
				}
				if unplacedOnly {
					args["unplacedOnly"] = true
				}
				if repoMetadata {
					if cmd.Flags().Changed("tag") {
						args["tags"] = tags
					}
					if clearTags {
						args["tags"] = []string{}
					}
					if cmd.Flags().Changed("description") {
						args["description"] = description
					}
				}
				if verb == "bind" || (kind == "repo" && verb == "add") {
					args["relativePath"] = relative
					if expectedIdentity != "" {
						args["expectedDirectoryIdentity"] = expectedIdentity
					}
					if expectedCommit != "" {
						args["expectedCommit"] = expectedCommit
					}
					if expectedRemote != "" {
						args["expectedRemote"] = expectedRemote
					}
				}
				if verb == "remove" {
					if *nonInteractive && !keep && !quarantine {
						dispatch.write(application.Failure(application.ID("req"), "USER_SELECTION_REQUIRED", "Choose --keep-files or --quarantine explicitly for removal."))
						return
					}
					policy := "keep-files"
					if quarantine {
						policy = "quarantine"
					}
					args["removalPolicy"] = policy
					args["acknowledgeRisk"] = risk
				}
				if mode == "execute" && !*yes {
					dispatch.write(application.Failure(application.ID("req"), "USER_SELECTION_REQUIRED", "Review with --plan, or explicitly confirm this change with --yes."))
					return
				}
				if cmd.Flags().Changed("metadata-backup") {
					if mode == "execute" || len(args) != 1 || metadataBackup == "" {
						dispatch.write(application.Failure(dispatch.effectiveRequestID(), "INVALID_ARGUMENT", "Use --metadata-backup alone with --plan or --dry-run."))
						return
					}
					result := dispatch.app.BackupMetadata(cmd.Context(), dispatch.effectiveRequestID(), metadataBackup, *dispatch.workspace, values[0])
					if !result.OK {
						dispatch.write(result)
						return
					}
					args = result.Data.(map[string]any)
				}
				dispatch.run(cmd, kind+"."+verb, mode, args)
			}
			g.AddCommand(command)
		}
	}
	operations := group("operation")
	var historyCursor, historyID, historySearch, historyFrom, historyUntil string
	history := &cobra.Command{Use: "history", Short: "Read a page of file, Git, and catalog operation summaries", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) {
		args := map[string]any{}
		for key, value := range map[string]string{
			"cursor": historyCursor, "operationId": historyID, "search": historySearch,
			"from": historyFrom, "until": historyUntil,
		} {
			if value != "" {
				args[key] = value
			}
		}
		dispatch.run(cmd, "operation.history", "execute", args)
	}}
	history.Flags().StringVar(&historyCursor, "cursor", "", "Read a page using a returned next or previous cursor")
	history.Flags().StringVar(&historyID, "operation", "", "Show the summary for one operation ID")
	history.Flags().StringVar(&historySearch, "search", "", "Filter by operation, state, or relative path")
	history.Flags().StringVar(&historyFrom, "from", "", "Inclusive RFC 3339 timestamp")
	history.Flags().StringVar(&historyUntil, "until", "", "Exclusive RFC 3339 timestamp")
	operations.AddCommand(history)
	operations.AddCommand(&cobra.Command{Use: "list", Short: "Inspect durable file work and recovery receipts", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) { dispatch.run(cmd, "operation.list", "execute", map[string]any{}) }})
	for _, verb := range []string{"show", "resume", "cancel"} {
		operations.AddCommand(&cobra.Command{Use: verb + " OPERATION_ID", Short: "Inspect, resume, or stop recorded file work without rollback", Args: cobra.ExactArgs(1), Run: func(cmd *cobra.Command, values []string) {
			dispatch.run(cmd, "operation."+verb, "execute", map[string]any{"operationId": values[0]})
		}})
	}
	trash := group("trash")
	trash.AddCommand(&cobra.Command{Use: "list", Short: "List this workspace's local quarantine receipts", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) { dispatch.run(cmd, "trash.list", "execute", map[string]any{}) }})
	var destination string
	var restorePlan, restoreDry bool
	restore := &cobra.Command{Use: "restore OPERATION_ID ENTITY_ID", Short: "Plan restoration of a quarantined subtree to an absent destination", Args: cobra.ExactArgs(2), Run: func(cmd *cobra.Command, values []string) {
		mode := "execute"
		if restorePlan {
			mode = "plan"
		}
		if restoreDry {
			mode = "dry-run"
		}
		if mode == "execute" && !*yes {
			dispatch.write(application.Failure(application.ID("req"), "USER_SELECTION_REQUIRED", "Review restoration with --plan or confirm with --yes."))
			return
		}
		args := map[string]any{"operationId": values[0], "entityId": values[1]}
		if destination != "" {
			args["destination"] = destination
		}
		dispatch.run(cmd, "trash.restore", mode, args)
	}}
	restore.Flags().StringVar(&destination, "destination", "", "Restore beneath a registered category or root at this relative path")
	restore.Flags().BoolVar(&restorePlan, "plan", false, "Save a restore plan")
	restore.Flags().BoolVar(&restoreDry, "dry-run", false, "Preview without saving")
	restore.MarkFlagsMutuallyExclusive("plan", "dry-run")
	trash.AddCommand(restore)
	trash.AddCommand(&cobra.Command{Use: "inspect", Short: "Verify local quarantine copies and show completed restorations and purges", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) { dispatch.run(cmd, "trash.inspect", "execute", map[string]any{}) }})
	var purgeAck, purgePlan, purgeDry bool
	purge := &cobra.Command{Use: "purge OPERATION_ID ENTITY_ID", Short: "Review irreversible deletion of a quarantined copy, including local files and unpushed commits", Args: cobra.ExactArgs(2), Run: func(cmd *cobra.Command, values []string) {
		if !purgeAck || (!purgePlan && !purgeDry) {
			dispatch.write(application.Failure(application.ID("req"), "USER_SELECTION_REQUIRED", "Local files and unpushed commits will be lost permanently. Use --acknowledge-risk with --plan or --dry-run, then approve the reviewed plan separately."))
			return
		}
		mode := "plan"
		if purgeDry {
			mode = "dry-run"
		}
		dispatch.run(cmd, "trash.purge", mode, map[string]any{"operationId": values[0], "entityId": values[1], "acknowledgeRisk": purgeAck})
	}}
	purge.Flags().BoolVar(&purgeAck, "acknowledge-risk", false, "Acknowledge irreversible loss of local files and unpushed commits")
	purge.Flags().BoolVar(&purgePlan, "plan", false, "Save for explicit plan approval")
	purge.Flags().BoolVar(&purgeDry, "dry-run", false, "Preview without saving")
	purge.MarkFlagsMutuallyExclusive("plan", "dry-run")
	trash.AddCommand(purge)
	var conflictID, choice, newName, newParent, newPath string
	var resolveDry bool
	resolve := &cobra.Command{Use: "resolve PLAN_ID", Short: "Create a fresh plan from one explicit local conflict decision", Args: cobra.ExactArgs(1), Run: func(cmd *cobra.Command, values []string) {
		resolution := map[string]any{"conflictId": conflictID, "choice": choice}
		if cmd.Flags().Changed("name") {
			resolution["name"] = newName
		}
		if cmd.Flags().Changed("parent") {
			resolution["parentId"] = parent(newParent)
		}
		if cmd.Flags().Changed("path") {
			resolution["relativePath"] = newPath
		}
		mode := "execute"
		if resolveDry {
			mode = "dry-run"
		}
		dispatch.run(cmd, "plan.resolve", mode, map[string]any{"planId": values[0], "resolutions": []any{resolution}})
	}}
	resolve.Flags().StringVar(&conflictID, "conflict", "", "Conflict ID from the blocked plan")
	_ = resolve.MarkFlagRequired("conflict")
	resolve.Flags().StringVar(&choice, "choice", "", "Allowed decision: skip, choose-placement, bind-existing, keep-local, or use-remote")
	_ = resolve.MarkFlagRequired("choice")
	resolve.Flags().StringVar(&newName, "name", "", "New portable directory name")
	resolve.Flags().StringVar(&newParent, "parent", "", "New parent category ID or root")
	resolve.Flags().StringVar(&newPath, "path", "", "Explicit existing relative path for a binding decision")
	resolve.Flags().BoolVar(&resolveDry, "dry-run", false, "Do not save the resolved plan")
	group("plan").AddCommand(resolve)
	var removeKeep, removeQuarantine, removeRisk, removePlan, removeDry bool
	remove := &cobra.Command{Use: "remove", Short: "Remove this explicit workspace's list while preserving its root", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) {
		if *nonInteractive && !removeKeep && !removeQuarantine {
			dispatch.write(application.Failure(application.ID("req"), "USER_SELECTION_REQUIRED", "Choose --keep-files or --quarantine explicitly."))
			return
		}
		mode := "execute"
		if removePlan {
			mode = "plan"
		}
		if removeDry {
			mode = "dry-run"
		}
		if mode == "execute" && !*yes {
			dispatch.write(application.Failure(application.ID("req"), "USER_SELECTION_REQUIRED", "Review removal with --plan or confirm with --yes."))
			return
		}
		policy := "keep-files"
		if removeQuarantine {
			policy = "quarantine"
		}
		dispatch.run(cmd, "workspace.remove", mode, map[string]any{"removalPolicy": policy, "acknowledgeRisk": removeRisk})
	}}
	remove.Flags().BoolVar(&removeKeep, "keep-files", false, "Keep every local folder")
	remove.Flags().BoolVar(&removeQuarantine, "quarantine", false, "Quarantine bound subtrees while preserving the workspace root and unbound root files")
	remove.MarkFlagsMutuallyExclusive("keep-files", "quarantine")
	remove.Flags().BoolVar(&removeRisk, "acknowledge-risk", false, "Acknowledge unknown Git status")
	remove.Flags().BoolVar(&removePlan, "plan", false, "Save a removal plan")
	remove.Flags().BoolVar(&removeDry, "dry-run", false, "Preview without saving")
	remove.MarkFlagsMutuallyExclusive("plan", "dry-run")
	group("workspace").AddCommand(remove)
}
