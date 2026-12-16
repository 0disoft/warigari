package cli

import (
	"encoding/json"
	"github.com/spf13/cobra"
	"warigari/internal/application"
	"warigari/internal/domain"
)

func addSetupCommands(root *cobra.Command, d commandDispatcher, yes *bool) {
	group := &cobra.Command{Use: "setup", Short: "Review and resume local device setup"}
	group.AddCommand(&cobra.Command{Use: "inspect", Short: "Check prerequisites and list local setup records", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) { d.run(cmd, "setup.inspect", "execute", map[string]any{}) }})
	var mode, review, bundle string
	var profiles []string
	var networkLimit int
	var independent bool
	var ids, names []string
	plan := &cobra.Command{Use: "plan", Short: "Save a local selection and review the next setup step", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) {
		if bundle != "" {
			data, err := readWorkspaceTransferFile(bundle)
			var group struct {
				Profiles []string `json:"profileIds"`
			}
			v, vErr := domain.DefaultValidator()
			if err == nil && vErr == nil {
				_, err = v.CheckBytes("profile-bundle", data, nil)
			}
			if vErr != nil || err != nil || json.Unmarshal(data, &group) != nil {
				d.write(application.Failure(d.effectiveRequestID(), "INVALID_ARGUMENT", "Choose a valid version 1 profile bundle."))
				return
			}
			profiles = group.Profiles
		}
		if mode == "" {
			mode = "all"
			if len(profiles) > 0 {
				mode = "session"
			} else if len(ids) > 0 {
				mode = "selected"
			}
		}
		args := map[string]any{"mode": mode}
		if independent {
			args["continueIndependent"] = true
		}
		if cmd.Flags().Changed("network-limit") {
			args["networkLimit"] = networkLimit
		}
		if len(profiles) > 0 {
			if len(profiles) == 1 {
				args["profileId"] = profiles[0]
			} else {
				args["profileIds"] = profiles
			}
		}
		if len(ids) > 0 {
			args["repositoryIds"] = ids
		}
		if len(names) > 0 {
			args["credentialNames"] = names
		}
		d.run(cmd, "setup.plan", "execute", args)
	}}
	plan.Flags().BoolVar(&independent, "continue-independent", false, "Continue independently reviewed groups after Git failures (all or selected)")
	plan.Flags().IntVar(&networkLimit, "network-limit", 2, "Restore download concurrency (1-8)")
	plan.Flags().StringVar(&mode, "mode", "", "all, selected, session, reconnect or catalog")
	plan.Flags().StringArrayVar(&profiles, "profile", nil, "Restore a shared profile (repeat for an ordered bundle)")
	plan.Flags().StringArrayVar(&ids, "repo", nil, "Select a repository ID (repeatable)")
	plan.Flags().StringArrayVar(&names, "credential", nil, "Verify a vault name (repeatable, never supply a value)")
	plan.Flags().StringVar(&bundle, "bundle", "", "Read an ordered profile bundle file")
	plan.MarkFlagsMutuallyExclusive("bundle", "profile", "repo")
	group.AddCommand(plan)
	for _, action := range []string{"verify", "resume", "cancel", "progress"} {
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
