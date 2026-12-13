// Package cli adapts Cobra commands to the shared application service.
package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/spf13/cobra"
	"io"
	"os"
	"strconv"
	"strings"
	"warigari/internal/adapters/httpui"
	"warigari/internal/application"
	"warigari/internal/domain"
)

type commandDispatcher struct {
	app         *application.Service
	write       func(application.Result)
	workspace   *string
	requestID   *string
	interactive func() bool
	lastCommand *string
	childExit   func(int)
}

func (d commandDispatcher) effectiveRequestID() string {
	if *d.requestID != "" {
		return *d.requestID
	}
	return application.ID("req")
}

func (d commandDispatcher) run(cmd *cobra.Command, name, mode string, args map[string]any) {
	d.write(d.result(cmd, name, mode, args))
}

func (d commandDispatcher) result(cmd *cobra.Command, name, mode string, args map[string]any) application.Result {
	if d.lastCommand != nil {
		*d.lastCommand = name
	}
	wsID := *d.workspace
	if commandScope(name) == "workspace" {
		var err error
		wsID, err = resolveWorkspaceID(cmd.Context(), d.app, wsID, d.interactive())
		if err != nil {
			var fault *domain.Fault
			if errors.As(err, &fault) {
				return application.Failure(d.effectiveRequestID(), fault.Code, fault.Message)
			}
			return application.Failure(d.effectiveRequestID(), "IO_FAILED", "Could not resolve the local workspace.")
		}
	}
	return d.app.Dispatch(cmd.Context(), application.Request{
		APIVersion:  application.APIVersion,
		RequestID:   d.effectiveRequestID(),
		Command:     name,
		WorkspaceID: wsID,
		Mode:        mode,
		Arguments:   args,
	})
}

func jsonRequested(args []string) bool {
	value := false
	for _, arg := range args {
		if arg == "--" {
			break
		}
		if arg == "--json" || arg == "-j" {
			value = true
		}
		if flag, raw, hasValue := strings.Cut(arg, "="); hasValue && (flag == "--json" || flag == "-j") {
			value = true
			if parsed, err := strconv.ParseBool(raw); err == nil {
				value = parsed
			}
		}
	}
	return value
}

func Execute(ctx context.Context, args []string, input io.Reader, output, diagnostics io.Writer, app *application.Service) int {
	terminal, ok := output.(*os.File)
	return execute(ctx, args, input, output, diagnostics, app, ok && terminalInput(input) && terminalInput(terminal))
}

func execute(ctx context.Context, args []string, input io.Reader, output, diagnostics io.Writer, app *application.Service, attachedToTerminal bool) int {
	ctx, cancelOutput := context.WithCancel(ctx)
	defer cancelOutput()
	jsonMode := jsonRequested(args)
	nonInteractive, yes, versionFlag := false, false, false
	interactive := func() bool { return attachedToTerminal && !nonInteractive && !jsonMode }
	workspace, requestID, lastCommand := "", "", ""
	emitted := false
	foreground := false
	outputFailed := false
	status := 0
	write := func(result application.Result) {
		if application.ValidRequestID(requestID) {
			result.RequestID = requestID
		}
		if result.Status == "failed" && len(result.Errors) > 0 && result.Errors[0].Code == "CANCELLED" {
			result.Status = "cancelled"
		}
		emitted = true
		status = result.ExitCode()
		if jsonMode {
			if err := json.NewEncoder(output).Encode(result); err != nil {
				outputFailed = true
				cancelOutput()
				status = 5
				_, _ = fmt.Fprintln(diagnostics, "IO_FAILED: The result output could not be written.")
			}
			return
		}
		if !result.OK {
			for _, problem := range result.Errors {
				_, _ = fmt.Fprintf(diagnostics, "%s: %s\n", problem.Code, problem.Message)
			}
			return
		}
		if interactive() {
			if handled, err := formatHumanOutput(output, lastCommand, result.Data); handled {
				if err != nil {
					outputFailed = true
					cancelOutput()
					status = 5
					_, _ = fmt.Fprintln(diagnostics, "IO_FAILED: The result output could not be written.")
				}
				return
			}
		}
		data, _ := json.MarshalIndent(result.Data, "", "  ")
		if _, err := fmt.Fprintln(output, string(data)); err != nil {
			outputFailed = true
			cancelOutput()
			status = 5
		}
	}
	root := &cobra.Command{Use: "warigari", Short: "Portable project layouts across laptops", SilenceErrors: true, SilenceUsage: true, Args: cobra.NoArgs, CompletionOptions: cobra.CompletionOptions{DisableDefaultCmd: true}}
	root.SetIn(input)
	root.SetOut(output)
	root.SetErr(diagnostics)
	root.SetArgs(args)
	root.PersistentFlags().BoolVarP(&jsonMode, "json", "j", jsonMode, "Write one machine-readable JSON result")
	root.PersistentFlags().BoolVar(&nonInteractive, "non-interactive", false, "Never wait for input or open a login flow")
	root.PersistentFlags().BoolVarP(&yes, "yes", "y", false, "Confirm explicit choices; never bypass deletion or conflict rules")
	root.PersistentFlags().StringVarP(&workspace, "workspace", "w", "", "Workspace ID (or name in interactive mode) for scoped commands")
	root.PersistentFlags().StringVar(&requestID, "request-id", "", "Stable req_UUID for an idempotent mutation retry")
	_ = root.RegisterFlagCompletionFunc("workspace", workspaceCompletionFunc(app))
	root.Flags().BoolVar(&versionFlag, "version", false, "Show the application version")
	root.RunE = func(cmd *cobra.Command, args []string) error {
		if versionFlag {
			lastCommand = "version"
			write(app.Execute(application.ID("req"), "version"))
			return nil
		}
		return cmd.Help()
	}
	defaultHelp := root.HelpFunc()
	root.SetHelpFunc(func(cmd *cobra.Command, args []string) {
		if jsonMode {
			write(application.Success(application.ID("req"), map[string]any{"usage": cmd.UseLine(), "implementedCommands": application.Implemented, "phase": app.Version()["phase"]}))
			return
		}
		defaultHelp(cmd, args)
	})
	for _, name := range []string{"version", "doctor", "schema"} {
		name := name
		root.AddCommand(&cobra.Command{Use: name, Short: map[string]string{"version": "Show build and contract versions", "doctor": "Inspect dependencies and platform paths without writing", "schema": "Show contracts and implemented capabilities"}[name], Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
			lastCommand = name
			write(app.Execute(application.ID("req"), name))
			return nil
		}})
	}
	root.PersistentPreRunE = func(cmd *cobra.Command, _ []string) error {
		if jsonMode {
			nonInteractive = true
		}
		return validateFlags(cmd, workspace, requestID, jsonMode)
	}
	addRequestCommand(root, app, write, &yes)
	addUpgradeCommands(root, app, write, &yes)
	addVaultCommands(root, app, write, interactive, &yes)
	dispatch := commandDispatcher{app: app, write: write, workspace: &workspace, requestID: &requestID, interactive: interactive, lastCommand: &lastCommand, childExit: func(code int) { emitted = true; status = code }}
	addWorkspaceCommands(root, dispatch, &yes)
	addDiscoveryCommands(root, dispatch, &yes)
	addFileCommands(root, dispatch, &yes, &nonInteractive)
	addGitCommands(root, dispatch, &yes, &nonInteractive, &jsonMode, diagnostics)
	addGitLabBrowseCommands(root, dispatch)
	addSyncCommands(root, dispatch, &yes, &nonInteractive)
	addApprovedJobCommands(root, dispatch, &yes)
	addCatalogCommands(root, dispatch, &yes)
	addRestoreProfileCommands(root, dispatch, &yes)
	var port int
	var noOpen, noAutoSync, noAutoUpdate bool
	ui := &cobra.Command{Use: "ui", Short: "Open the bundled local web interface", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
		if port < 0 || port > 65535 {
			write(application.Failure(application.ID("req"), "INVALID_ARGUMENT", "The port must be between 0 and 65535."))
			return nil
		}
		if nonInteractive && !noOpen {
			write(application.Failure(application.ID("req"), "USER_SELECTION_REQUIRED", "Use --no-open for a non-interactive UI server."))
			return nil
		}
		foreground = true
		app.AutoSyncEnabled = !noAutoSync
		runErr := app.WithLifecycle(false, func() error {
			return httpui.Run(ctx, app, port, !cmd.Flags().Changed("port"), noOpen, !noAutoUpdate, func(ready httpui.Ready) {
				if jsonMode {
					result := application.Success(application.ID("req"), ready)
					result.Status = "accepted"
					write(result)
				} else {
					emitted = true
					_, writeErr := fmt.Fprintf(output, "Warigari %s\nLocal UI: %s\nPrivate launch file: %s\nPress Ctrl+C to stop. Closing the browser tab leaves the server running.\n", ready.Version, ready.URL, ready.LaunchFile)
					if writeErr != nil {
						outputFailed = true
						status = 5
						cancelOutput()
					}
				}
			}, diagnostics)
		})
		if runErr != nil {
			code := "IO_FAILED"
			var fault *domain.Fault
			if errors.As(runErr, &fault) {
				code = fault.Code
			}
			result := application.Failure(application.ID("req"), code, runErr.Error())
			if !emitted {
				write(result)
			} else {
				status = result.ExitCode()
				_, _ = fmt.Fprintln(diagnostics, "The local UI server stopped unexpectedly.")
			}
		}
		return nil
	}}
	ui.Flags().IntVar(&port, "port", 0, "Loopback port (omit to reuse the remembered port, 0 to select a temporary port)")
	ui.Flags().BoolVar(&noOpen, "no-open", false, "Keep the browser closed; open the private launch file manually")
	ui.Flags().BoolVar(&noAutoSync, "no-auto-sync", false, "Pause automatic catalog downloads and uploads for this UI process")
	ui.Flags().BoolVar(&noAutoUpdate, "no-auto-update", false, "Disable automatic executable updates for this UI process")
	ui.AddCommand(
		&cobra.Command{Use: "check-history", Short: "Read recent catalog and archive checks saved for this device profile", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) {
			dispatch.run(cmd, "ui.check-history", "execute", map[string]any{})
		}},
		&cobra.Command{Use: "status", Short: "Check whether the local UI server is running", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
			lastCommand = "ui.status"
			info, err := httpui.QueryInstance(ctx, app)
			if err != nil {
				write(application.Failure(application.ID("req"), "IO_FAILED", err.Error()))
				return nil
			}
			write(application.Success(application.ID("req"), info))
			return nil
		}},
		&cobra.Command{Use: "open", Short: "Open a running local UI server in the browser with a fresh session link", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
			handoff, running, err := httpui.RequestLaunch(ctx, app)
			if err != nil {
				write(application.Failure(application.ID("req"), "IO_FAILED", err.Error()))
				return nil
			}
			if !running {
				write(application.Failure(application.ID("req"), "RESOURCE_NOT_FOUND", "No running local UI server was found. Start one with wrgr ui."))
				return nil
			}
			if err := httpui.OpenBrowser(ctx, app, handoff); err != nil {
				write(application.Failure(application.ID("req"), "IO_FAILED", "The browser could not be opened."))
				return nil
			}
			write(application.Success(application.ID("req"), map[string]any{"opened": true, "url": handoff.URL, "version": handoff.Version}))
			return nil
		}},
		&cobra.Command{Use: "stop", Short: "Stop a running local UI server cleanly", Args: cobra.NoArgs, RunE: func(cmd *cobra.Command, args []string) error {
			stopped, err := httpui.RequestStop(ctx, app)
			if err != nil {
				write(application.Failure(application.ID("req"), "IO_FAILED", err.Error()))
				return nil
			}
			write(application.Success(application.ID("req"), map[string]any{"stopped": stopped}))
			return nil
		}},
	)
	root.AddCommand(ui)
	root.AddCommand(&cobra.Command{
		Use:       "completion [bash|zsh|fish|powershell]",
		Short:     "Generate shell completion",
		Long:      "Generate shell completion scripts for bash, zsh, fish, or powershell (registers both warigari and wrgr).\n\nExamples:\n  PowerShell: wrgr completion powershell | Out-String | Invoke-Expression\n  Bash:       source <(wrgr completion bash)\n  Zsh:        source <(wrgr completion zsh)\n  Fish:       wrgr completion fish | source",
		ValidArgs: []string{"bash", "zsh", "fish", "powershell"},
		Args:      cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			var script bytes.Buffer
			var err error
			switch args[0] {
			case "bash":
				err = root.GenBashCompletionV2(&script, true)
			case "zsh":
				err = root.GenZshCompletion(&script)
			case "fish":
				err = root.GenFishCompletion(&script, true)
			case "powershell":
				err = root.GenPowerShellCompletionWithDesc(&script)
			default:
				write(application.Failure(application.ID("req"), "INVALID_ARGUMENT", "Choose bash, zsh, fish, or powershell."))
				return nil
			}
			if err != nil {
				return err
			}
			generated := script.String()
			switch args[0] {
			case "bash":
				generated += "\ncomplete -o default -F __start_warigari wrgr\n"
			case "zsh":
				generated = strings.ReplaceAll(generated, "#compdef warigari", "#compdef warigari wrgr")
				generated = strings.ReplaceAll(generated, "compdef _warigari warigari", "compdef _warigari warigari wrgr")
			case "fish":
				for _, line := range strings.Split(generated, "\n") {
					if strings.Contains(line, "complete -c warigari ") {
						generated += "\n" + strings.Replace(line, "complete -c warigari ", "complete -c wrgr ", 1)
					}
				}
			case "powershell":
				generated = strings.ReplaceAll(generated, "-CommandName 'warigari'", "-CommandName 'warigari', 'wrgr'")
			}
			if jsonMode {
				write(application.Success(application.ID("req"), map[string]any{"shell": args[0], "script": generated}))
			} else {
				emitted = true
				_, err = io.WriteString(output, generated)
				if err != nil {
					return domain.Fail("IO_FAILED", "The completion output could not be written.")
				}
			}
			return err
		}})
	root.SetFlagErrorFunc(func(cmd *cobra.Command, err error) error {
		return domain.Fail("INVALID_ARGUMENT", sanitizeFlagError(cmd, err))
	})
	cmd, err := root.ExecuteContextC(ctx)
	if err != nil {
		if cmd == nil {
			cmd = root
		}
		code, message := "INVALID_ARGUMENT", sanitizeFlagError(cmd, err)
		var fault *domain.Fault
		if errors.As(err, &fault) {
			code, message = fault.Code, fault.Message
		}
		if strings.HasPrefix(err.Error(), "unknown command") {
			code, message = "UNKNOWN_COMMAND", "Unknown command. Run wrgr --help."
		}
		result := application.Failure(application.ID("req"), code, message)
		if !emitted {
			write(result)
		} else {
			_, _ = fmt.Fprintf(diagnostics, "%s: %s\n", code, message)
		}
		if outputFailed {
			return 5
		}
		return result.ExitCode()
	}
	if outputFailed {
		return 5
	}
	if ctx.Err() != nil && (foreground || !emitted) {
		return 130
	}
	return status
}
