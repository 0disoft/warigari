package cli

import (
	"github.com/spf13/cobra"

	"warigari/internal/adapters/storage"
	"warigari/internal/application"
)

func addRehearsalCommand(group *cobra.Command, dispatch commandDispatcher) {
	var options storage.RehearsalOptions
	cmd := &cobra.Command{Use: "rehearse [BUNDLE]", Short: "Rehearse a migration before importing, binding, or cloning", Args: cobra.MaximumNArgs(1)}
	cmd.Flags().StringVar(&options.Root, "root", "", "Existing absolute directory to inspect, or use the linked root")
	cmd.Flags().StringArrayVar(&options.RepositoryIDs, "repository", nil, "Repository ID to check; repeat to select a subset")
	cmd.Flags().StringArrayVar(&options.CredentialNames, "credential", nil, "Exact vault entry name to check; never enter a value")
	cmd.Flags().BoolVar(&options.CheckRemotes, "check-remotes", false, "Check Git read access for up to 32 distinct routes")
	cmd.Flags().BoolVar(&options.AllBatches, "all-batches", false, "Check every remaining batch of 32 routes with --check-remotes")
	cmd.Flags().StringVar(&options.RemoteCursor, "remote-cursor", "", "Resume or retry routes from a previous remote check")
	cmd.Flags().StringVar(&options.Transport, "transport", "", "HTTPS or SSH; defaults to each bundle pin's transport or HTTPS")
	cmd.Run = func(cmd *cobra.Command, args []string) {
		id := dispatch.effectiveRequestID()
		if (*dispatch.workspace == "") == (len(args) == 0) {
			dispatch.write(application.Failure(id, "INVALID_ARGUMENT", "Choose exactly one workspace ID or bundle file."))
			return
		}
		options.Root = normalizeInteractiveRoot(options.Root, dispatch.interactive())
		if len(args) != 0 {
			raw, err := readWorkspaceTransferFile(args[0])
			if err != nil {
				dispatch.write(application.Failure(id, "IO_FAILED", "Provide a readable workspace bundle of at most 8 MiB."))
				return
			}
			dispatch.write(dispatch.app.RehearseBundle(cmd.Context(), id, raw, options))
			return
		}
		arguments := map[string]any{"checkRemotes": options.CheckRemotes}
		if options.AllBatches {
			arguments["allBatches"] = true
		}
		if options.RemoteCursor != "" {
			arguments["remoteCursor"] = options.RemoteCursor
		}
		if options.Root != "" {
			arguments["root"] = options.Root
		}
		if options.Transport != "" {
			arguments["transport"] = options.Transport
		}
		if len(options.RepositoryIDs) != 0 {
			arguments["repositoryIds"] = options.RepositoryIDs
		}
		if len(options.CredentialNames) != 0 {
			arguments["credentialNames"] = options.CredentialNames
		}
		dispatch.run(cmd, "workspace.rehearse", "execute", arguments)
	}
	group.AddCommand(cmd)
}
