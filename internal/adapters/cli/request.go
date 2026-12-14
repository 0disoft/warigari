package cli

import (
	"errors"
	"github.com/spf13/cobra"
	"io"
	"os"
	"warigari"
	"warigari/internal/application"
	"warigari/internal/domain"
)

// request is a typed application request bridge, never a shell or Git argument runner.
func addRequestCommand(root *cobra.Command, app *application.Service, write func(application.Result), yes *bool) {
	var file string
	command := &cobra.Command{Use: "request", Short: "Submit one strict application JSON request from a file or stdin", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) {
		if file == "" {
			write(application.Failure(application.ID("req"), "INVALID_ARGUMENT", "Select a request file or explicit stdin (-)."))
			return
		}
		var input io.Reader = cmd.InOrStdin()
		if file != "-" {
			info, e := os.Lstat(file)
			if e != nil {
				write(application.Failure(application.ID("req"), "IO_FAILED", "The request file could not be read."))
				return
			}
			if !info.Mode().IsRegular() {
				write(application.Failure(application.ID("req"), "INVALID_ARGUMENT", "Select one ordinary request file or explicit stdin (-)."))
				return
			}
			opened, e := os.Open(file)
			if e != nil {
				write(application.Failure(application.ID("req"), "IO_FAILED", "The request file could not be opened."))
				return
			}
			defer opened.Close()
			info, e = opened.Stat()
			if e != nil || !info.Mode().IsRegular() {
				write(application.Failure(application.ID("req"), "INVALID_ARGUMENT", "Select one ordinary request file or explicit stdin (-)."))
				return
			}
			input = opened
		}
		raw, e := io.ReadAll(io.LimitReader(input, (128<<10)+1))
		if e != nil || len(raw) > 128<<10 {
			write(application.Failure(application.ID("req"), "SCHEMA_INVALID", "The request is unreadable or exceeds 128 KiB."))
			return
		}
		responseID := application.ID("req")
		if parsed, parseErr := domain.Parse(raw); parseErr == nil {
			if fields, ok := parsed.(map[string]any); ok {
				if id, ok := fields["requestId"].(string); ok && application.ValidRequestID(id) {
					responseID = id
				}
			}
		}
		request, e := application.DecodeRequest(raw)
		if len(raw) > 64<<10 && (e != nil || !application.LargeSelection(request.Command)) {
			write(application.Failure(responseID, "SCHEMA_INVALID", "Only setup plans and handoff checks may exceed 64 KiB."))
			return
		}
		if e != nil {
			if job, jobErr := application.DecodeJobRequest(raw); jobErr == nil {
				if job.Action == "submit" && !*yes {
					result := application.Failure(job.RequestID, "USER_SELECTION_REQUIRED", "Review the intent and pass --yes to submit it.")
					result.APIVersion = 2
					write(result)
					return
				}
				write(app.DispatchJob(cmd.Context(), job))
				return
			}
			code := "SCHEMA_INVALID"
			var fault *domain.Fault
			if errors.As(e, &fault) {
				code = fault.Code
			}
			write(application.Failure(responseID, code, "Provide one supported strict application request without extra or duplicate fields."))
			return
		}
		if request.Command == "auth.login" {
			write(application.Failure(request.RequestID, "AUTH_REQUIRED", "Run gh auth login --hostname github.com --web in an interactive terminal, then explicitly select the account."))
			return
		}
		if warigari.NeedsConfirmation(request.Command, request.Mode) && !*yes {
			write(application.Failure(request.RequestID, "USER_SELECTION_REQUIRED", "Preview this request or explicitly confirm its execution with --yes. Choices and preconditions are still required."))
			return
		}
		write(app.Dispatch(cmd.Context(), request))
	}}
	command.Flags().StringVar(&file, "file", "", "Request JSON file, or - to read one request from stdin (64 KiB maximum)")
	_ = command.MarkFlagRequired("file")
	root.AddCommand(command)
}
