package cli

import (
	"github.com/spf13/cobra"
	"warigari/internal/application"
)

func addDiscoveryCommands(root *cobra.Command, app *application.Service, write func(application.Result), workspace, requestID *string, yes *bool) {
	var exclude, includeDefaults, excludeDefaults []string
	run := func(cmd *cobra.Command, name, mode string, args map[string]any) {
		id := *requestID
		if id == "" {
			id = application.ID("req")
		}
		write(app.Dispatch(cmd.Context(), application.Request{APIVersion: 1, RequestID: id, Command: name, WorkspaceID: *workspace, Mode: mode, Arguments: args}))
	}
	scan := &cobra.Command{Use: "scan", Short: "Preview existing folders and Git roots without changing them", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) {
		args := map[string]any{}
		if len(exclude) > 0 {
			args["exclude"] = exclude
		}
		if len(includeDefaults) > 0 {
			args["includeDefaults"] = includeDefaults
		}
		if len(excludeDefaults) > 0 {
			args["excludeDefaults"] = excludeDefaults
		}
		run(cmd, "scan", "execute", args)
	}}
	scan.Flags().StringArrayVar(&exclude, "exclude", nil, "Additional ordered Git-style ignore pattern; repeatable and device-local")
	scan.Flags().StringArrayVar(&includeDefaults, "include-default", nil, "Include a normally excluded directory name; repeatable")
	scan.Flags().StringArrayVar(&excludeDefaults, "exclude-default", nil, "Restore an excluded default name; repeatable")
	var scanID string
	var candidates []string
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
			write(application.Failure(application.ID("req"), "USER_SELECTION_REQUIRED", "Review registration with --plan or --dry-run, or explicitly confirm with --yes."))
			return
		}
		run(cmd, "scan.register", mode, map[string]any{"scanId": scanID, "candidateIds": candidates})
	}}
	register.Flags().StringVar(&scanID, "scan", "", "Saved discovery scan ID")
	_ = register.MarkFlagRequired("scan")
	register.Flags().StringArrayVar(&candidates, "candidate", nil, "Explicit candidate ID to register; repeat up to 128 times")
	_ = register.MarkFlagRequired("candidate")
	register.Flags().BoolVar(&plan, "plan", false, "Save a registration plan without applying it")
	register.Flags().BoolVar(&dry, "dry-run", false, "Preview without saving a plan")
	register.MarkFlagsMutuallyExclusive("plan", "dry-run")
	scan.AddCommand(register)
	root.AddCommand(scan)
}
