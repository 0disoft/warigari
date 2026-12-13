package cli

import (
	"errors"
	"os"
	"os/exec"
	"runtime"

	"github.com/spf13/cobra"
	"warigari/internal/application"
	"warigari/internal/domain"
)

func addActivation(group *cobra.Command, d commandDispatcher) {
	for _, action := range []string{"show", "shell", "exec"} {
		var repo string
		c := &cobra.Command{Use: action, Short: "Use the verified project environment without changing global PATH", Args: cobra.NoArgs}
		if action == "exec" {
			c.Use = "exec --repo ID -- PROGRAM [ARG...]"
			c.Args = func(cmd *cobra.Command, args []string) error {
				if cmd.ArgsLenAtDash() != 0 || len(args) == 0 || args[0] == "" {
					return domain.Fail("INVALID_ARGUMENT", "Provide a program after --.")
				}
				return nil
			}
		}
		c.Flags().StringVar(&repo, "repo", "", "Repository ID")
		_ = c.MarkFlagRequired("repo")
		c.RunE = func(cmd *cobra.Command, args []string) error {
			jsonMode, _ := cmd.Flags().GetBool("json")
			if action != "show" && jsonMode {
				return domain.Fail("INVALID_ARGUMENT", "Use environment show --json for a preview. Child processes use raw streams.")
			}
			result := d.result(cmd, "environment.show", "execute", map[string]any{"repositoryId": repo})
			if !result.OK || action == "show" {
				d.write(result)
				return nil
			}
			a, ok := result.Data.(application.Activation)
			if !ok || !a.CanLaunch {
				return domain.Fail("PLAN_BLOCKED", "Inspect the project with environment show and resolve outstanding checks.")
			}
			if action == "shell" {
				shell := os.Getenv("SHELL")
				if runtime.GOOS == "windows" {
					shell = os.Getenv("COMSPEC")
					if shell == "" {
						shell = "cmd.exe"
					}
				} else if shell == "" {
					shell = "/bin/sh"
				}
				args = []string{shell}
			}
			path, err := a.Resolve(args[0])
			if err != nil {
				return domain.Fail("DEPENDENCY_MISSING", "The selected program is unavailable.")
			}
			child := exec.CommandContext(cmd.Context(), path, args[1:]...)
			child.Dir = a.Directory
			child.Env = a.ChildEnvironment(os.Environ())
			child.Stdin, child.Stdout, child.Stderr = cmd.InOrStdin(), cmd.OutOrStdout(), cmd.ErrOrStderr()
			if err := child.Run(); err != nil {
				var exit *exec.ExitError
				if !errors.As(err, &exit) {
					return domain.Fail("IO_FAILED", "The selected program could not start.")
				}
				d.childExit(exit.ExitCode())
			} else {
				d.childExit(0)
			}
			return nil
		}
		group.AddCommand(c)
	}
}
