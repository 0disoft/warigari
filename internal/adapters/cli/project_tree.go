package cli

import "github.com/spf13/cobra"

func addProjectTreeCommand(root *cobra.Command, dispatch commandDispatcher) {
	var search, tag, filter, sort, focus string
	var attention, descending bool
	var page int
	cmd := &cobra.Command{
		Use: "project-tree", Short: "Read a page of the project hierarchy", Args: cobra.NoArgs,
		Run: func(cmd *cobra.Command, _ []string) {
			args := map[string]any{"page": page, "attention": attention, "descending": descending}
			for key, value := range map[string]string{"search": search, "tag": tag, "gitFilter": filter, "sort": sort, "focus": focus} {
				if value != "" {
					args[key] = value
				}
			}
			dispatch.run(cmd, "workspace.project-tree", "execute", args)
		},
	}
	flags := cmd.Flags()
	flags.StringVar(&search, "search", "", "Search catalog paths, descriptions, tags, remote names, or observed branches")
	flags.StringVar(&tag, "tag", "", "Filter by exact project tag")
	flags.StringVar(&filter, "git-filter", "", "Filter observed Git status: dirty, incoming, or outgoing")
	flags.StringVar(&sort, "sort", "", "Sort sibling repositories: name, branch, incoming, outgoing, or status")
	flags.StringVar(&focus, "focus", "", "Return the page containing this repository ID")
	flags.BoolVar(&attention, "attention", false, "Show projects and folders whose placement requires attention")
	flags.BoolVar(&descending, "descending", false, "Reverse the selected sort order")
	flags.IntVar(&page, "page", 1, "Page number, with 40 rows per page")
	root.AddCommand(cmd)
}
