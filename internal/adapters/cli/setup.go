package cli

import (
	"github.com/spf13/cobra"
	"warigari/internal/application"
)

func addSetupCommands(root *cobra.Command, d commandDispatcher, yes *bool) {
	group := &cobra.Command{Use: "setup", Short: "Review and resume local device setup"}
	group.AddCommand(&cobra.Command{Use: "inspect", Short: "Check prerequisites and list local setup records", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) { d.run(cmd, "setup.inspect", "execute", map[string]any{}) }})
	var mode, profile, review string
	var ids, names []string
	plan := &cobra.Command{Use: "plan", Short: "Save a local selection and review the next setup step", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) {
		if mode == "" {
			mode = "all"
			if profile != "" {
				mode = "session"
			} else if len(ids) > 0 {
				mode = "selected"
			}
		}
		args := map[string]any{"mode": mode}
		if profile != "" {
			args["profileId"] = profile
		}
		if len(ids) > 0 {
			args["repositoryIds"] = ids
		}
		if len(names) > 0 {
			args["credentialNames"] = names
		}
		d.run(cmd, "setup.plan", "execute", args)
	}}
	plan.Flags().StringVar(&mode, "mode", "", "all, selected, session, reconnect or catalog")
	plan.Flags().StringVar(&profile, "profile", "", "Restore a saved session by profile ID")
	plan.Flags().StringArrayVar(&ids, "repo", nil, "Select a repository ID (repeatable)")
	plan.Flags().StringArrayVar(&names, "credential", nil, "Verify a vault name (repeatable, never supply a value)")
	group.AddCommand(plan)
	for _, action := range []string{"verify", "resume", "cancel"} {
		group.AddCommand(&cobra.Command{Use: action + " SETUP_ID", Args: cobra.ExactArgs(1), Run: func(cmd *cobra.Command, args []string) {
			if action == "cancel" && !*yes {
				d.write(application.Failure(d.effectiveRequestID(), "USER_SELECTION_REQUIRED", "Pass --yes to stop setup without deleting projects."))
				return
			}
			d.run(cmd, "setup."+action, "execute", map[string]any{"setupId": args[0]})
		}})
	}
	apply := &cobra.Command{Use: "apply", Short: "Run exactly one reviewed setup step", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) {
		if !*yes {
			d.write(application.Failure(d.effectiveRequestID(), "USER_SELECTION_REQUIRED", "Confirm the current setup review with --yes."))
			return
		}
		d.submitJob(cmd.Context(), application.JobIntent{Command: "setup.apply", Arguments: map[string]any{"review": review}}, true)
	}}
	apply.Flags().StringVar(&review, "review", "", "Exact approval from setup plan or resume")
	_ = apply.MarkFlagRequired("review")
	group.AddCommand(apply)
	root.AddCommand(group)
}
