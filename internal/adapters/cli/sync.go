package cli

import (
	"strings"

	"warigari/internal/adapters/httpui"
	"warigari/internal/application"

	"github.com/spf13/cobra"
)

func addSyncCommands(root *cobra.Command, dispatch commandDispatcher, yes, nonInteractive *bool) {
	groupShorts := map[string]string{
		"sync":   "Connect, upload, and download the private project catalog",
		"orphan": "Review and remove device-local orphan bindings",
	}
	group := func(name string) *cobra.Command {
		for _, c := range root.Commands() {
			if c.Name() == name {
				return c
			}
		}
		c := &cobra.Command{Use: name, Short: groupShorts[name]}
		root.AddCommand(c)
		return c
	}
	sync := group("sync")
	var search, filterWorkspace, kind string
	var page int
	var recorded, summaryOnly, includeExcluded bool
	var entityIDs []string
	placements := &cobra.Command{Use: "placements", Short: "Search local catalog placements or inspect a page of recorded bindings", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) {
		args := map[string]any{"page": page, "recorded": recorded, "summaryOnly": summaryOnly, "search": search}
		if includeExcluded {
			args["includeExcluded"] = true
		}
		if filterWorkspace != "" {
			args["filterWorkspaceId"] = filterWorkspace
		}
		if kind != "" {
			args["kind"] = kind
		}
		if len(entityIDs) != 0 {
			args["entityIds"] = entityIDs
		}
		dispatch.run(cmd, "sync.placements", "execute", args)
	}}
	placements.Flags().StringVar(&search, "search", "", "Filter by catalog path")
	placements.Flags().StringVar(&filterWorkspace, "for-workspace", "", "Filter by workspace ID")
	placements.Flags().StringVar(&kind, "kind", "", "Filter by placement action: category.place, repo.place, repo.clone, or local-binding")
	placements.Flags().IntVar(&page, "page", 1, "Page number, with 20 rows per page")
	placements.Flags().BoolVar(&recorded, "recorded", false, "Inspect recorded rather than pending placements")
	placements.Flags().BoolVar(&includeExcluded, "include-excluded", false, "Show the full catalog without applying device exclusions")
	placements.Flags().BoolVar(&summaryOnly, "summary", false, "Return counts and requested metadata without inspecting folders")
	placements.Flags().StringArrayVar(&entityIDs, "entity", nil, "Also return metadata for this entity ID (repeatable)")
	sync.AddCommand(placements)
	sync.AddCommand(&cobra.Command{Use: "recovery OPERATION_ID", Short: "Inspect catalog transfer evidence without accessing the remote", Args: cobra.ExactArgs(1), Run: func(cmd *cobra.Command, args []string) {
		dispatch.run(cmd, "sync.recovery", "execute", map[string]any{"operationId": args[0]})
	}})
	sync.AddCommand(&cobra.Command{Use: "status", Short: "Inspect manual catalog connection, pending placements, and retained orphans", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) { dispatch.run(cmd, "sync.status", "execute", map[string]any{}) }})
	sync.AddCommand(&cobra.Command{Use: "automatic-status", Short: "Inspect live automatic catalog transfers and the latest check", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) {
		*dispatch.lastCommand = "sync.automatic-status"
		id := dispatch.effectiveRequestID()
		status, err := httpui.QueryCatalogAutomation(cmd.Context(), dispatch.app)
		if err != nil {
			dispatch.write(application.Failure(id, "IO_FAILED", "Could not read automatic catalog status: "+err.Error()))
			return
		}
		dispatch.write(application.Success(id, status))
	}})
	for _, verb := range []string{"connect", "create", "upload", "download"} {
		var plan, dry bool
		var migrateCatalog bool
		var gitLabRepositories []string
		var repository, branch, transport, owner, name string
		c := &cobra.Command{Use: verb, Short: "Review manual private catalog synchronization without moving project folders", Args: cobra.NoArgs}
		c.Flags().BoolVar(&plan, "plan", false, "Preview this catalog change")
		c.Flags().BoolVar(&dry, "dry-run", false, "Inspect without saving a plan")
		c.MarkFlagsMutuallyExclusive("plan", "dry-run")
		if verb == "upload" {
			c.Flags().StringArrayVar(&gitLabRepositories, "gitlab-repository", nil, "Include this repository's GitLab mapping; repeat to select more")
		}
		if verb == "upload" || verb == "download" {
			c.Flags().BoolVar(&migrateCatalog, "migrate-catalog", false, "Review a version 2 catalog migration or adoption")
		}
		if verb == "connect" {
			c.Flags().StringVar(&repository, "repository", "", "Canonical GitHub owner/repository")
			_ = c.MarkFlagRequired("repository")
		}
		if verb == "create" {
			c.Flags().StringVar(&owner, "owner", "", "GitHub owner login")
			c.Flags().StringVar(&name, "name", "", "New private catalog repository name")
			_ = c.MarkFlagRequired("owner")
			_ = c.MarkFlagRequired("name")
		}
		if verb == "connect" || verb == "create" {
			c.Flags().StringVar(&branch, "branch", "main", "Selected catalog branch")
			c.Flags().StringVar(&transport, "transport", "https", "https or ssh")
		}
		c.Run = func(cmd *cobra.Command, _ []string) {
			mode := "execute"
			if plan {
				mode = "plan"
			}
			if dry {
				mode = "dry-run"
			}
			if mode == "execute" && !*yes {
				dispatch.write(application.Failure(application.ID("req"), "USER_SELECTION_REQUIRED", "Review with --plan or explicitly confirm this catalog change with --yes."))
				return
			}
			args := map[string]any{}
			if migrateCatalog {
				args["migrateCatalog"] = true
			}
			if len(gitLabRepositories) > 0 {
				args["gitLabRepositoryIds"] = gitLabRepositories
			}
			if verb == "connect" {
				parts := strings.Split(repository, "/")
				if len(parts) != 2 {
					dispatch.write(application.Failure(application.ID("req"), "INVALID_ARGUMENT", "Use a canonical owner/repository identity."))
					return
				}
				args["repository"] = map[string]any{"host": "github.com", "owner": parts[0], "name": parts[1]}
			}
			if verb == "create" {
				args["owner"] = owner
				args["name"] = name
			}
			if verb == "connect" || verb == "create" {
				args["branch"] = branch
				args["transport"] = transport
			}
			dispatch.run(cmd, "sync."+verb, mode, args)
		}
		sync.AddCommand(c)
	}
	var attachRoot string
	var attachPlan, attachDry bool
	attach := &cobra.Command{Use: "attach", Short: "Assign a local root to an accepted workspace without changing its shared ID", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) {
		mode := "execute"
		if attachPlan {
			mode = "plan"
		}
		if attachDry {
			mode = "dry-run"
		}
		if mode == "execute" && !*yes {
			dispatch.write(application.Failure(application.ID("req"), "USER_SELECTION_REQUIRED", "Review root attachment with --plan or confirm with --yes."))
			return
		}
		dispatch.run(cmd, "workspace.attach", mode, map[string]any{"root": attachRoot})
	}}
	attach.Flags().StringVar(&attachRoot, "root", "", "Existing absolute device-local directory")
	_ = attach.MarkFlagRequired("root")
	attach.Flags().BoolVar(&attachPlan, "plan", false, "Save a root attachment plan")
	attach.Flags().BoolVar(&attachDry, "dry-run", false, "Do not save the plan")
	attach.MarkFlagsMutuallyExclusive("plan", "dry-run")
	group("workspace").AddCommand(attach)
	group("workspace").AddCommand(&cobra.Command{Use: "reconcile", Short: "List accepted desired versus actual placements; apply each item through category/repo place", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) {
		dispatch.run(cmd, "workspace.reconcile", "execute", map[string]any{})
	}})
	for _, kind := range []string{"category", "repo"} {
		var plan, dry, useExisting bool
		c := &cobra.Command{Use: "place ENTITY_ID", Short: "Plan a missing category or relocation to its accepted catalog placement", Args: cobra.ExactArgs(1), Run: func(cmd *cobra.Command, args []string) {
			mode := "execute"
			if plan {
				mode = "plan"
			}
			if dry {
				mode = "dry-run"
			}
			if mode == "execute" && !*yes {
				dispatch.write(application.Failure(application.ID("req"), "USER_SELECTION_REQUIRED", "Review placement with --plan or confirm with --yes."))
				return
			}
			key := "categoryId"
			if kind == "repo" {
				key = "repositoryId"
			}
			arguments := map[string]any{key: args[0]}
			if len(args) > 1 {
				arguments = map[string]any{"categoryIds": args}
			}
			if useExisting {
				arguments["useExisting"] = true
			}
			dispatch.run(cmd, kind+".place", mode, arguments)
		}}
		c.Flags().BoolVar(&plan, "plan", false, "Save a physical placement plan")
		c.Flags().BoolVar(&dry, "dry-run", false, "Do not save the plan")
		c.MarkFlagsMutuallyExclusive("plan", "dry-run")
		if kind == "category" {
			c.Use += " [ENTITY_ID...]"
			c.Args = cobra.RangeArgs(1, 128)
			c.Flags().BoolVar(&useExisting, "use-existing", false, "Verify and bind an ordinary directory at the desired path")
		}
		group(kind).AddCommand(c)
	}
	var keep, quarantine, risk, orphanPlan, orphanDry bool
	c := &cobra.Command{Use: "remove ENTITY_ID", Short: "Explicitly unlink or quarantine a retained local orphan", Args: cobra.ExactArgs(1), Run: func(cmd *cobra.Command, args []string) {
		if *nonInteractive && !keep && !quarantine {
			dispatch.write(application.Failure(application.ID("req"), "USER_SELECTION_REQUIRED", "Choose --keep-files or --quarantine explicitly."))
			return
		}
		mode := "execute"
		if orphanPlan {
			mode = "plan"
		}
		if orphanDry {
			mode = "dry-run"
		}
		if mode == "execute" && !*yes {
			dispatch.write(application.Failure(application.ID("req"), "USER_SELECTION_REQUIRED", "Review orphan removal with --plan or confirm with --yes."))
			return
		}
		policy := "keep-files"
		if quarantine {
			policy = "quarantine"
		}
		dispatch.run(cmd, "orphan.remove", mode, map[string]any{"entityId": args[0], "removalPolicy": policy, "acknowledgeRisk": risk})
	}}
	c.Flags().BoolVar(&keep, "keep-files", false, "Remove this local association and preserve files")
	c.Flags().BoolVar(&quarantine, "quarantine", false, "Move the explicitly selected orphan to recoverable quarantine")
	c.MarkFlagsMutuallyExclusive("keep-files", "quarantine")
	c.Flags().BoolVar(&risk, "acknowledge-risk", false, "Acknowledge unknown Git status for quarantine")
	c.Flags().BoolVar(&orphanPlan, "plan", false, "Save the removal plan")
	c.Flags().BoolVar(&orphanDry, "dry-run", false, "Do not save the plan")
	c.MarkFlagsMutuallyExclusive("plan", "dry-run")
	group("orphan").AddCommand(c)
}
