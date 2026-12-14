package cli

import (
	"github.com/spf13/cobra"
	"warigari/internal/application"
)

func addTransferCommands(root *cobra.Command, d commandDispatcher, yes *bool) {
	group := &cobra.Command{Use: "transfer", Short: "Move committed Git history between devices without a network"}
	for _, name := range []string{"export", "inspect", "import", "restore", "resume", "compare"} {
		o := application.TransferOptions{Action: name}
		cmd := &cobra.Command{Use: name, Short: map[string]string{
			"export":  "Estimate or write selected HEAD histories; tracked history can contain sensitive data",
			"inspect": "Verify checksums, prerequisites and Git objects",
			"import":  "Preview or merge portable workspace metadata",
			"restore": "Review or restore missing checkouts without overwriting local work",
			"resume":  "Recheck all bindings and restore remaining missing checkouts",
			"compare": "Compare placement, commits, runtimes and credential availability",
		}[name], Args: cobra.NoArgs, Run: func(cmd *cobra.Command, args []string) {
			o.Workspace = *d.workspace
			o.Confirmed = *yes
			d.write(d.app.Transfer(cmd.Context(), d.effectiveRequestID(), o))
		}}
		flag := "file"
		if name == "export" {
			flag = "output"
			cmd.Flags().StringArrayVar(&o.IDs, "repo", nil, "Select repository IDs (repeatable)")
			_ = cmd.MarkFlagRequired("repo")
		}
		cmd.Flags().StringVar(&o.File, flag, "", "Local .warigari package path")
		_ = cmd.MarkFlagRequired(flag)
		cmd.Flags().StringVar(&o.Base, "base", "", "Verified full package for incremental transfers")
		if name == "compare" {
			cmd.Flags().BoolVar(&o.Mismatches, "mismatches", false, "Only show rows needing review")
			cmd.Flags().StringVar(&o.HTML, "html", "", "Write a new standalone HTML report")
		} else if name != "inspect" {
			cmd.Flags().StringVar(&o.Review, "review", "", "Apply the preview digest with --yes")
		}
		group.AddCommand(cmd)
	}
	root.AddCommand(group)
}
