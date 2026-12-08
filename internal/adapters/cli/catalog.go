package cli

import (
	"strings"

	"github.com/spf13/cobra"

	"warigari/internal/application"
)

func addCatalogCommands(root *cobra.Command, dispatch commandDispatcher, yes *bool) {
	group := &cobra.Command{Use: "catalog", Short: "Review changes to the catalog data format"}
	var expected string
	migrate := &cobra.Command{Use: "migrate", Short: "Review or apply a local version 2 catalog migration", Args: cobra.NoArgs}
	migrate.Flags().StringVar(&expected, "expect-review", "", "Review digest for the exact catalog to migrate")
	migrate.Run = func(cmd *cobra.Command, _ []string) {
		if (expected != "") != *yes {
			dispatch.write(application.Failure(dispatch.effectiveRequestID(), "USER_SELECTION_REQUIRED", "To apply, pass both --expect-review and --yes."))
			return
		}
		if expected != "" {
			dispatch.run(cmd, "catalog.migrate", "execute", map[string]any{"review": expected})
			return
		}
		dispatch.run(cmd, "catalog.migrate", "plan", map[string]any{})
	}
	var origin, upstream, share, sourceReview string
	source := &cobra.Command{Use: "source PLACEMENT_ID", Short: "Review or apply a version 2 repository source", Args: cobra.ExactArgs(1)}
	source.Flags().StringVar(&origin, "origin", "", "Origin as github:owner/repository or gitlab:namespace/project")
	source.Flags().StringVar(&upstream, "upstream", "", "Optional upstream as provider:project")
	source.Flags().StringVar(&share, "share-from", "", "Reuse the source of a different checkout placement")
	source.Flags().StringVar(&sourceReview, "expect-review", "", "Review digest for this exact source change")
	source.Run = func(cmd *cobra.Command, values []string) {
		if (sourceReview != "") != *yes {
			dispatch.write(application.Failure(dispatch.effectiveRequestID(), "USER_SELECTION_REQUIRED", "To apply, pass both --expect-review and --yes."))
			return
		}
		args := map[string]any{"placementId": values[0]}
		for field, value := range map[string]string{"origin": origin, "upstream": upstream} {
			if value == "" {
				continue
			}
			provider, project, ok := strings.Cut(value, ":")
			if !ok {
				dispatch.write(application.Failure(dispatch.effectiveRequestID(), "INVALID_ARGUMENT", "Specify each remote as provider:project."))
				return
			}
			args[field] = map[string]any{"provider": provider, "project": project}
		}
		if share != "" {
			args["shareFrom"] = share
		}
		mode := "plan"
		if sourceReview != "" {
			args["review"], mode = sourceReview, "execute"
		}
		dispatch.run(cmd, "catalog.source", mode, args)
	}
	group.AddCommand(migrate, source)
	root.AddCommand(group)
}
