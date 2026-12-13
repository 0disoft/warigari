package cli

import (
	"github.com/spf13/cobra"
	"warigari/internal/application"
	"warigari/internal/domain"
)

func addEnvironmentCommands(root *cobra.Command, dispatch commandDispatcher, yes *bool) {
	group := &cobra.Command{Use: "environment", Short: "Inspect project requirements, install reviewed runtimes and verify restored work"}
	for _, name := range []string{"inspect", "plan", "apply", "verify"} {
		var ids, names, versions []string
		var review, profile, manifest string
		cmd := &cobra.Command{Use: name, Args: cobra.NoArgs, Short: map[string]string{"inspect": "Inspect selected project requirements", "plan": "Review exact runtime installations", "apply": "Install the exact reviewed versions", "verify": "Verify restored projects and required tools"}[name]}
		cmd.Flags().StringArrayVar(&ids, "repo", nil, "Select a repository ID (repeatable), defaults to saved selection")
		cmd.Flags().StringArrayVar(&names, "credential", nil, "Required vault entry name (repeatable)")
		cmd.Flags().StringArrayVar(&versions, "tool", nil, "Choose an exact declared runtime, e.g. node@22.14.0")
		cmd.Flags().StringVar(&profile, "profile", "", "Check pins for this workspace in a shared restore profile")
		cmd.Flags().StringVar(&manifest, "manifest", "", "Check a local restore manifest with full commit IDs")
		cmd.MarkFlagsMutuallyExclusive("repo", "manifest", "profile")
		if name == "apply" {
			cmd.Flags().StringVar(&review, "review", "", "Digest from environment plan")
			_ = cmd.MarkFlagRequired("review")
		}
		cmd.Run = func(cmd *cobra.Command, _ []string) {
			id := dispatch.effectiveRequestID()
			if name == "apply" && !*yes {
				dispatch.write(application.Failure(id, "USER_SELECTION_REQUIRED", "Pass --yes to approve the exact runtime plan."))
				return
			}
			args := map[string]any{}
			if len(ids) > 0 {
				args["repositoryIds"] = ids
			}
			if len(names) > 0 {
				args["credentialNames"] = names
			}
			if len(versions) > 0 {
				args["versions"] = versions
			}
			if profile != "" {
				args["profileId"] = profile
			}
			if review != "" {
				args["review"] = review
			}
			if manifest != "" {
				data, err := readWorkspaceTransferFile(manifest)
				if err != nil {
					dispatch.write(application.Failure(id, "IO_FAILED", "Choose a readable restore manifest."))
					return
				}
				value, err := domain.Parse(data)
				if err != nil {
					dispatch.write(application.Failure(id, "SCHEMA_INVALID", "Invalid restore manifest."))
					return
				}
				args["manifest"] = value
			}
			dispatch.run(cmd, "environment."+name, "execute", args)
		}
		group.AddCommand(cmd)
	}
	var repo string
	var pins, credentials []string
	save := &cobra.Command{Use: "save", Short: "Create .warigari-environment.json without overwriting existing files", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) {
		if !*yes {
			dispatch.write(application.Failure(dispatch.effectiveRequestID(), "USER_SELECTION_REQUIRED", "Review your exact tool versions and credential names and pass --yes to create the project file."))
			return
		}
		args := map[string]any{"repositoryId": repo}
		if len(pins) > 0 {
			args["versions"] = pins
		}
		if len(credentials) > 0 {
			args["credentialNames"] = credentials
		}
		dispatch.run(cmd, "environment.save", "execute", args)
	}}
	save.Flags().StringVar(&repo, "repo", "", "Repository ID")
	_ = save.MarkFlagRequired("repo")
	save.Flags().StringArrayVar(&pins, "tool", nil, "Exact runtime, e.g. node@22.14.0 (repeatable)")
	save.Flags().StringArrayVar(&credentials, "credential", nil, "Required vault entry name, never its value (repeatable)")
	group.AddCommand(save)
	group.AddCommand(&cobra.Command{Use: "inventory", Short: "Estimate unreferenced managed runtime sizes across linked projects", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) {
		dispatch.run(cmd, "environment.inventory", "execute", map[string]any{})
	}})
	addActivation(group, dispatch)
	root.AddCommand(group)
}
