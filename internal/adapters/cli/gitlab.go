package cli

import (
	"github.com/spf13/cobra"
	"warigari/internal/application"
)

func addGitLabCommands(group *cobra.Command, dispatch commandDispatcher, yes *bool) {
	read := &cobra.Command{Use: "gitlab REPOSITORY_ID", Short: "Show a device-local GitLab.com project mapping", Args: cobra.ExactArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			dispatch.run(cmd, "repo.gitlab", "execute", map[string]any{"repositoryId": args[0]})
		}}
	var expected, project string
	set := &cobra.Command{Use: "set-gitlab REPOSITORY_ID", Short: "Set or clear a reviewed device-local GitLab.com project mapping", Args: cobra.ExactArgs(1),
		Run: func(cmd *cobra.Command, args []string) {
			if !*yes {
				dispatch.write(application.Failure(dispatch.effectiveRequestID(), "USER_SELECTION_REQUIRED", "Review the GitLab mapping and confirm with --yes."))
				return
			}
			dispatch.run(cmd, "repo.set-gitlab", "execute", map[string]any{"repositoryId": args[0], "project": project, "expectedProject": expected})
		}}
	set.Flags().StringVar(&project, "project", "", "GitLab namespace/project path; pass an empty value to clear")
	set.Flags().StringVar(&expected, "expect-project", "", "Last observed GitLab project, empty if unmapped")
	_ = set.MarkFlagRequired("project")
	_ = set.MarkFlagRequired("expect-project")
	group.AddCommand(read, set)
}
