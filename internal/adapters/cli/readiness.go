package cli

import "github.com/spf13/cobra"

func addReadinessCommand(group *cobra.Command, dispatch commandDispatcher) {
	var ids, names []string
	cmd := &cobra.Command{Use: "readiness", Short: "Check local readiness for selected projects without contacting remotes", Args: cobra.NoArgs}
	cmd.Flags().StringArrayVar(&ids, "repository", nil, "Project ID to check; defaults to the saved restore selection")
	cmd.Flags().StringArrayVar(&names, "credential", nil, "Exact vault entry name to check; never enter a value")
	cmd.Run = func(cmd *cobra.Command, _ []string) {
		args := map[string]any{}
		if len(ids) > 0 {
			args["repositoryIds"] = ids
		}
		if len(names) > 0 {
			args["credentialNames"] = names
		}
		dispatch.run(cmd, "workspace.readiness", "execute", args)
	}
	group.AddCommand(cmd)

	var remoteIDs []string
	var transport string
	probe := &cobra.Command{Use: "remote-access", Short: "Explicitly check Git read access for selected catalog projects", Args: cobra.NoArgs}
	probe.Flags().StringArrayVar(&remoteIDs, "repository", nil, "Repository ID to check; repeat for up to 32 IDs")
	_ = probe.MarkFlagRequired("repository")
	probe.Flags().StringVar(&transport, "transport", "https", "Git transport to check: https or ssh")
	probe.Run = func(cmd *cobra.Command, _ []string) {
		dispatch.run(cmd, "workspace.remote-access", "execute", map[string]any{"repositoryIds": remoteIDs, "transport": transport})
	}
	group.AddCommand(probe)
}
