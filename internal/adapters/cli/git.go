package cli

import (
	"github.com/spf13/cobra"
	"io"
	"os/exec"
	"warigari/internal/application"
)

func addGitCommands(root *cobra.Command, dispatch commandDispatcher, yes, nonInteractive, jsonMode *bool, diagnostics io.Writer) {
	groupShorts := map[string]string{
		"auth":   "Inspect and select GitHub CLI authentication",
		"github": "List and create private GitHub repositories",
		"repo":   "List, organize, and run Git operations on repositories",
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
	for _, verb := range []string{"status", "fetch", "pull", "push", "clone"} {
		var ids []string
		var all, plan, dry, cached bool
		var concurrency int
		var github, gitlab, name, category, transport, revision, branch, alternate, remote string
		c := &cobra.Command{Use: verb, Short: "Inspect or plan explicitly selected bounded Git work", Args: cobra.NoArgs}
		c.Flags().StringArrayVar(&ids, "repo", nil, "Explicit repository ID; repeat for a batch")
		c.Flags().BoolVar(&all, "all", false, "Explicitly select every repository in this workspace (maximum 128)")
		c.MarkFlagsMutuallyExclusive("repo", "all")
		if verb != "status" {
			c.Flags().IntVar(&concurrency, "concurrency", 4, "Maximum parallel items, 1–16")
		}
		if verb == "status" {
			c.Flags().BoolVar(&cached, "cached", false, "Read prior observations as stale; unavailable is never zero")
		} else {
			c.Flags().BoolVar(&plan, "plan", false, "Save a Git plan without transport or checkout")
			c.Flags().BoolVar(&dry, "dry-run", false, "Inspect a plan without saving")
			c.MarkFlagsMutuallyExclusive("plan", "dry-run")
		}
		if verb == "clone" {
			c.Flags().StringVar(&github, "github", "", "Canonical owner/repository for a new catalog entry")
			c.Flags().StringVar(&gitlab, "gitlab", "", "GitLab.com namespace/project for a new catalog entry")
			c.Flags().StringVar(&branch, "branch", "", "Clone a branch with tracking; review via --plan")
			c.MarkFlagsMutuallyExclusive("github", "gitlab")
			c.Flags().StringVar(&name, "name", "", "Portable destination directory name")
			c.Flags().StringVar(&category, "category", "root", "Verified category ID or root")
			c.Flags().StringVar(&transport, "transport", "https", "https or ssh")
			c.Flags().StringVar(&revision, "revision", "", "Reviewed commit, branch, or tag for a detached checkout")
			c.MarkFlagsMutuallyExclusive("revision", "branch")
			c.Flags().StringVar(&alternate, "alternate-name", "", "Use a new sibling folder and keep the original binding")
			c.Flags().StringVar(&remote, "expect-remote", "", "Canonical remote identity from the restore file")
		}
		c.Run = func(cmd *cobra.Command, _ []string) {
			mode := "execute"
			if plan {
				mode = "plan"
			}
			if dry {
				mode = "dry-run"
			}
			if verb != "status" && mode == "execute" && !*yes {
				dispatch.write(application.Failure(application.ID("req"), "USER_SELECTION_REQUIRED", "Review Git work with --plan or explicitly confirm with --yes."))
				return
			}
			args := map[string]any{}
			if verb != "status" {
				args["concurrency"] = concurrency
			}
			if len(ids) > 0 {
				args["repositoryIds"] = ids
			}
			if all {
				args["all"] = true
			}
			if verb == "status" {
				args["cached"] = cached
			}
			if verb == "clone" {
				args["transport"] = transport
				if revision != "" {
					args["checkoutRevision"] = revision
				}
				if alternate != "" {
					args["alternateName"] = alternate
				}
				if remote != "" {
					args["expectedRemote"] = remote
				}
				if branch != "" {
					args["branch"] = branch
				}
				if github != "" {
					args["github"] = github
				}
				if gitlab != "" {
					args["gitlab"] = gitlab
				}
				if github != "" || gitlab != "" {
					args["categoryId"] = nil
					if category != "root" {
						args["categoryId"] = category
					}
					if name != "" {
						args["directoryName"] = name
					}
				}
			}
			dispatch.run(cmd, "repo."+verb, mode, args)
		}
		group("repo").AddCommand(c)
	}
	var retryIDs []string
	var retryDry bool
	retry := &cobra.Command{Use: "retry OPERATION_ID", Short: "Plan only explicitly selected unsuccessful Git items", Args: cobra.ExactArgs(1), Run: func(cmd *cobra.Command, args []string) {
		mode := "plan"
		if retryDry {
			mode = "dry-run"
		}
		dispatch.run(cmd, "operation.retry", mode, map[string]any{"operationId": args[0], "repositoryIds": retryIDs})
	}}
	retry.Flags().StringArrayVar(&retryIDs, "repo", nil, "Explicit unsuccessful item ID")
	_ = retry.MarkFlagRequired("repo")
	retry.Flags().BoolVar(&retryDry, "dry-run", false, "Do not save a retry plan")
	group("operation").AddCommand(retry)
	var publishPath, publishOwner, publishName, publishReview string
	var publishDescription, publishHomepage string
	var publishFiles, publishTopics []string
	var publishPlan, skipPublishMetadata, publishJob, waitForPublish bool
	publish := &cobra.Command{Use: "publish", Short: "Publish an existing folder as a private GitHub repository", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) {
		mode := "execute"
		args := map[string]any{"relativePath": publishPath, "name": publishName}
		flags := cmd.Flags()
		if skipPublishMetadata {
			if flags.Changed("description") || flags.Changed("homepage") || flags.Changed("topic") {
				dispatch.write(application.Failure(dispatch.effectiveRequestID(), "INVALID_ARGUMENT", "Use --skip-metadata on its own, without --description, --homepage or --topic."))
				return
			}
			args["skipMetadata"] = true
		} else {
			if !flags.Changed("description") || !flags.Changed("homepage") || !flags.Changed("topic") {
				dispatch.write(application.Failure(dispatch.effectiveRequestID(), "INVALID_ARGUMENT", "Provide --description, --homepage and at least one --topic, or explicitly use --skip-metadata."))
				return
			}
			args["description"], args["homepage"], args["topics"] = publishDescription, publishHomepage, publishTopics
		}
		if publishOwner != "" {
			args["owner"] = publishOwner
		}
		if publishPlan {
			mode = "plan"
		} else {
			if !*yes || publishReview == "" || len(publishFiles) == 0 {
				dispatch.write(application.Failure(application.ID("req"), "USER_SELECTION_REQUIRED", "Preview with --plan, then confirm the reviewed files and revision with --yes, --file and --review."))
				return
			}
			args["files"], args["review"] = publishFiles, publishReview
		}
		if waitForPublish && !publishJob {
			dispatch.write(application.Failure(dispatch.effectiveRequestID(), "INVALID_ARGUMENT", "Use --wait together with --job."))
			return
		}
		if publishJob {
			dispatch.submitWorkspaceJob(cmd.Context(), "repo.publish", args, waitForPublish)
			return
		}
		dispatch.run(cmd, "repo.publish", mode, args)
	}}
	publish.Flags().StringVar(&publishPath, "path", "", "Existing folder relative to the workspace")
	publish.Flags().StringVar(&publishOwner, "owner", "", "GitHub owner, default selected account")
	publish.Flags().StringVar(&publishName, "name", "", "New private GitHub repository name")
	publish.Flags().StringVar(&publishDescription, "description", "", "GitHub repository description")
	publish.Flags().StringVar(&publishHomepage, "homepage", "", "GitHub repository homepage URL")
	publish.Flags().StringArrayVar(&publishTopics, "topic", nil, "GitHub repository topic; repeat to add more")
	publish.Flags().BoolVar(&skipPublishMetadata, "skip-metadata", false, "Explicitly skip the GitHub description, homepage and topics")
	publish.Flags().StringVar(&publishReview, "review", "", "Revision returned by the preview")
	publish.Flags().StringArrayVar(&publishFiles, "file", nil, "Reviewed file to include in the initial commit; repeat to select more")
	publish.Flags().BoolVar(&publishPlan, "plan", false, "Review files and repository destination")
	publish.Flags().BoolVar(&publishJob, "job", false, "Submit approved publication as a durable job")
	publish.Flags().BoolVar(&waitForPublish, "wait", false, "Execute the approved job and return its final outcome")
	publish.MarkFlagsMutuallyExclusive("plan", "job")
	_ = publish.MarkFlagRequired("path")
	_ = publish.MarkFlagRequired("name")
	group("repo").AddCommand(publish)
	auth := group("auth")
	auth.AddCommand(&cobra.Command{Use: "status", Short: "Inspect accounts without printing credentials", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) { dispatch.run(cmd, "auth.status", "execute", map[string]any{}) }})
	var account string
	selectAccount := &cobra.Command{Use: "select", Short: "Explicitly switch gh's active account and record the selection", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) {
		if !*yes {
			dispatch.write(application.Failure(application.ID("req"), "USER_SELECTION_REQUIRED", "Use --yes to explicitly switch GitHub CLI's account."))
			return
		}
		dispatch.run(cmd, "auth.select", "execute", map[string]any{"account": account})
	}}
	selectAccount.Flags().StringVar(&account, "account", "", "Previously authenticated GitHub login")
	_ = selectAccount.MarkFlagRequired("account")
	auth.AddCommand(selectAccount)
	auth.AddCommand(&cobra.Command{Use: "login", Short: "Delegate a visible login to GitHub CLI in this terminal", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) {
		if *nonInteractive || *jsonMode || !terminalInput(cmd.InOrStdin()) {
			dispatch.write(application.Failure(application.ID("req"), "AUTH_REQUIRED", "Run gh auth login --hostname github.com --web in an interactive terminal, then auth select --account LOGIN --yes."))
			return
		}
		login := exec.CommandContext(cmd.Context(), "gh", "auth", "login", "--hostname", "github.com", "--web")
		login.Stdin = cmd.InOrStdin()
		login.Stdout = diagnostics
		login.Stderr = diagnostics
		if e := login.Run(); e != nil {
			dispatch.write(application.Failure(application.ID("req"), "AUTH_REQUIRED", "GitHub CLI login did not finish successfully."))
			return
		}
		dispatch.run(cmd, "auth.status", "execute", map[string]any{})
	}})
	github := group("github")
	var owner string
	var accessible bool
	list := &cobra.Command{Use: "list", Short: "List up to 100 accessible private repositories", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) {
		args := map[string]any{}
		if owner != "" {
			args["owner"] = owner
		}
		if accessible {
			args["accessible"] = true
		}
		dispatch.run(cmd, "github.list", "execute", args)
	}}
	list.Flags().StringVar(&owner, "owner", "", "Owner login, default selected account")
	list.Flags().BoolVar(&accessible, "accessible", false, "Include private repositories shared with the selected account")
	list.MarkFlagsMutuallyExclusive("owner", "accessible")
	github.AddCommand(list)
	var branchOwner, branchRepo string
	branches := &cobra.Command{Use: "branches", Short: "List branches in an accessible private repository", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) {
		dispatch.run(cmd, "github.branches", "execute", map[string]any{"owner": branchOwner, "name": branchRepo})
	}}
	branches.Flags().StringVar(&branchOwner, "owner", "", "User or organization login")
	branches.Flags().StringVar(&branchRepo, "name", "", "Private repository name")
	_ = branches.MarkFlagRequired("owner")
	_ = branches.MarkFlagRequired("name")
	github.AddCommand(branches)
	var createOwner, createName string
	var createPlan bool
	create := &cobra.Command{Use: "create", Short: "Explicitly create one private GitHub repository", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) {
		mode := "execute"
		if createPlan {
			mode = "plan"
		}
		if !createPlan && !*yes {
			dispatch.write(application.Failure(application.ID("req"), "USER_SELECTION_REQUIRED", "Preview with --plan or confirm private repository creation with --yes."))
			return
		}
		dispatch.run(cmd, "github.create", mode, map[string]any{"owner": createOwner, "name": createName})
	}}
	create.Flags().StringVar(&createOwner, "owner", "", "User or organization login")
	create.Flags().StringVar(&createName, "name", "", "New private repository name")
	create.Flags().BoolVar(&createPlan, "plan", false, "Show the creation request without creating a repository")
	_ = create.MarkFlagRequired("owner")
	_ = create.MarkFlagRequired("name")
	github.AddCommand(create)
}
