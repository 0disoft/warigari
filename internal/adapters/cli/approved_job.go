package cli

import (
	"context"
	"errors"

	"github.com/spf13/cobra"

	"warigari/internal/application"
	"warigari/internal/domain"
)

func (d commandDispatcher) submitJob(ctx context.Context, intent application.JobIntent, wait bool) {
	id := d.effectiveRequestID()
	job := d.app.DispatchJob(ctx, application.JobRequest{APIVersion: 2, RequestID: id, Action: "submit", Intent: &intent})
	if wait && job.OK {
		job = d.app.DispatchJob(ctx, application.JobRequest{APIVersion: 2, RequestID: id, Action: "run", JobID: id})
	}
	d.write(job)
}

func (d commandDispatcher) submitWorkspaceJob(ctx context.Context, command string, args map[string]any, wait bool) {
	workspace, err := resolveWorkspaceID(ctx, d.app, *d.workspace, d.interactive())
	if err != nil {
		var fault *domain.Fault
		if errors.As(err, &fault) {
			d.write(application.Failure(d.effectiveRequestID(), fault.Code, fault.Message))
		} else {
			d.write(application.Failure(d.effectiveRequestID(), "IO_FAILED", "Could not resolve the local workspace."))
		}
		return
	}
	d.submitJob(ctx, application.JobIntent{Command: command, WorkspaceID: workspace, Arguments: args}, wait)
}

func addApprovedJobCommands(root *cobra.Command, dispatch commandDispatcher, yes *bool) {
	group := &cobra.Command{Use: "job", Short: "Submit approved plans and inspect durable outcomes"}
	var wait bool
	submit := &cobra.Command{Use: "submit PLAN_ID", Short: "Accept a reviewed plan as a durable job", Args: cobra.ExactArgs(1)}
	submit.Flags().BoolVar(&wait, "wait", false, "Execute the accepted job and return its final outcome")
	submit.Run = func(cmd *cobra.Command, args []string) {
		if !*yes {
			dispatch.write(application.Failure(dispatch.effectiveRequestID(), "USER_SELECTION_REQUIRED", "Review the plan and pass --yes to submit it."))
			return
		}
		dispatch.submitJob(cmd.Context(), application.JobIntent{Command: "plan.apply", WorkspaceID: *dispatch.workspace,
			Arguments: map[string]any{"planId": args[0]}}, wait)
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
