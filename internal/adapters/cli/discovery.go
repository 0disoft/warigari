package cli

import (
	"github.com/spf13/cobra"
	"strings"
	"warigari/internal/application"
)

func addDiscoveryCommands(root *cobra.Command, dispatch commandDispatcher, yes *bool) {
	var repositoryID string
	var exclude, includeDefaults, excludeDefaults []string
	scan := &cobra.Command{Use: "scan", Short: "Preview existing folders and Git roots without changing them", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) {
		args := map[string]any{}
		if repositoryID != "" {
			args["repositoryId"] = repositoryID
		}
		if len(exclude) > 0 {
			args["exclude"] = exclude
		}
		if len(includeDefaults) > 0 {
			args["includeDefaults"] = includeDefaults
		}
		if len(excludeDefaults) > 0 {
			args["excludeDefaults"] = excludeDefaults
		}
		dispatch.run(cmd, "scan", "execute", args)
	}}
	scan.Flags().StringVar(&repositoryID, "for-repository", "", "Find unbound checkouts matching this catalog repository and inspect their local Git status")
	scan.Flags().StringArrayVar(&exclude, "exclude", nil, "Additional ordered Git-style ignore pattern; repeatable and device-local")
	scan.Flags().StringArrayVar(&includeDefaults, "include-default", nil, "Include a normally excluded directory name; repeatable")
	scan.Flags().StringArrayVar(&excludeDefaults, "exclude-default", nil, "Restore an excluded default name; repeatable")
	var scanID string
	var candidates, remoteChoices []string
	var plan, dry bool
	register := &cobra.Command{Use: "register", Short: "Register selected scan candidates and required category ancestors", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) {
		mode := "execute"
		if plan {
			mode = "plan"
		}
		if dry {
			mode = "dry-run"
		}
		if mode == "execute" && !*yes {
			dispatch.write(application.Failure(application.ID("req"), "USER_SELECTION_REQUIRED", "Review registration with --plan or --dry-run, or explicitly confirm with --yes."))
			return
		}
		args := map[string]any{"scanId": scanID, "candidateIds": candidates}
		if len(remoteChoices) != 0 {
			choices := make(map[string]string, len(remoteChoices))
			for _, choice := range remoteChoices {
				id, remote, valid := strings.Cut(choice, "=")
				if !valid || id == "" || remote == "" || choices[id] != "" {
					dispatch.write(application.Failure(application.ID("req"), "INVALID_ARGUMENT", "Use --remote CANDIDATE_ID=REMOTE_NAME once per selected checkout."))
					return
				}
				choices[id] = remote
			}
			args["remoteChoices"] = choices
		}
		dispatch.run(cmd, "scan.register", mode, args)
	}}
	register.Flags().StringVar(&scanID, "scan", "", "Saved discovery scan ID")
	_ = register.MarkFlagRequired("scan")
	register.Flags().StringArrayVar(&candidates, "candidate", nil, "Explicit candidate ID to register; repeat up to 128 times")
	_ = register.MarkFlagRequired("candidate")
	register.Flags().StringArrayVar(&remoteChoices, "remote", nil, "Choose the catalog identity for a multi-remote checkout (CANDIDATE_ID=REMOTE_NAME)")
	register.Flags().BoolVar(&plan, "plan", false, "Save a registration plan without applying it")
	register.Flags().BoolVar(&dry, "dry-run", false, "Preview without saving a plan")
	register.MarkFlagsMutuallyExclusive("plan", "dry-run")
	scan.AddCommand(register)
	root.AddCommand(scan)
}
