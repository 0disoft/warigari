package cli

import "github.com/spf13/cobra"

func addGitLabBrowseCommands(root *cobra.Command, dispatch commandDispatcher) {
	group := &cobra.Command{Use: "gitlab", Short: "Browse GitLab.com using the configured GitLab CLI account"}
	group.AddCommand(&cobra.Command{Use: "account", Short: "Read the active GitLab.com API account", Args: cobra.NoArgs,
		Run: func(cmd *cobra.Command, _ []string) { dispatch.run(cmd, "gitlab.account", "execute", map[string]any{}) }})
	for _, name := range []string{"projects", "branches"} {
		var account, search string
		var page int
		cmd := &cobra.Command{Use: name, Short: "Read one GitLab.com listing page", Args: cobra.NoArgs}
		if name == "branches" {
			cmd.Use += " PROJECT"
			cmd.Args = cobra.ExactArgs(1)
		}
		cmd.Flags().StringVar(&account, "account", "", "Expected GitLab.com account from gitlab account")
		_ = cmd.MarkFlagRequired("account")
		cmd.Flags().StringVar(&search, "search", "", "Search query")
		cmd.Flags().IntVar(&page, "page", 1, "Page number")
		cmd.Run = func(cmd *cobra.Command, positional []string) {
			args := map[string]any{"account": account, "search": search, "page": page}
			if name == "branches" {
				args["project"] = positional[0]
			}
			dispatch.run(cmd, "gitlab."+name, "execute", args)
		}
		group.AddCommand(cmd)
	}
	var transport string
	access := &cobra.Command{Use: "access PROJECT", Short: "Check Git transport independently of GitLab CLI", Args: cobra.ExactArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			dispatch.run(cmd, "gitlab.access", "execute", map[string]any{"project": args[0], "transport": transport})
		}}
	access.Flags().StringVar(&transport, "transport", "https", "https or ssh")
	group.AddCommand(access, &cobra.Command{Use: "placements PROJECT", Short: "Find existing catalog placements for this GitLab.com project", Args: cobra.ExactArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			dispatch.run(cmd, "gitlab.placements", "execute", map[string]any{"project": args[0]})
		}})
	root.AddCommand(group)
}
