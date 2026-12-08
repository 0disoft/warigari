package cli

import (
	"github.com/spf13/cobra"

	"warigari/internal/application"
)

func addApprovedJobCommands(root *cobra.Command, dispatch commandDispatcher, yes *bool) {
	group := &cobra.Command{Use: "job", Short: "Submit approved plans and inspect durable outcomes"}
	var wait bool
	submit := &cobra.Command{Use: "submit PLAN_ID", Short: "Accept a reviewed plan as a durable job", Args: cobra.ExactArgs(1)}
	submit.Flags().BoolVar(&wait, "wait", false, "Execute the accepted job and return its final outcome")
	submit.Run = func(cmd *cobra.Command, args []string) {
		id := dispatch.effectiveRequestID()
		if !*yes {
			dispatch.write(application.Failure(id, "USER_SELECTION_REQUIRED", "Review the plan and pass --yes to submit it."))
			return
		}
		job := dispatch.app.DispatchJob(cmd.Context(), application.JobRequest{APIVersion: 2, RequestID: id, Action: "submit",
			Intent: &application.JobIntent{Command: "plan.apply", WorkspaceID: *dispatch.workspace, Arguments: map[string]any{"planId": args[0]}}})
		if wait && job.OK {
			job = dispatch.app.DispatchJob(cmd.Context(), application.JobRequest{APIVersion: 2, RequestID: id, Action: "run", JobID: id})
		}
		dispatch.write(job)
	}
	group.AddCommand(submit)
	for _, action := range []string{"show", "run"} {
		group.AddCommand(&cobra.Command{Use: action + " JOB_ID", Short: "Inspect or execute an accepted job", Args: cobra.ExactArgs(1),
			Run: func(cmd *cobra.Command, args []string) {
				dispatch.write(dispatch.app.DispatchJob(cmd.Context(), application.JobRequest{APIVersion: 2,
					RequestID: dispatch.effectiveRequestID(), Action: action, JobID: args[0]}))
			}})
	}
	root.AddCommand(group)
}
