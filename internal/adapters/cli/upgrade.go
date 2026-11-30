package cli

import (
	"errors"
	"github.com/spf13/cobra"
	"path/filepath"
	"warigari"
	"warigari/frontend"
	"warigari/internal/adapters/httpui"
	"warigari/internal/adapters/storage"
	"warigari/internal/adapters/updates"
	"warigari/internal/application"
	"warigari/internal/domain"
)

func addUpgradeCommands(root *cobra.Command, app *application.Service, write func(application.Result), yes *bool) {
	var check bool
	var target string
	upgrade := &cobra.Command{Use: "upgrade", Short: "Check for updates or upgrade the verified global installation", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) {
		id := application.ID("req")
		if check {
			if cmd.Flags().Changed("yes") || cmd.Flags().Changed("target") {
				write(application.Failure(id, "INVALID_ARGUMENT", "Use --check on its own to inspect release availability."))
				return
			}
			write(app.UpdateStatus(cmd.Context(), id))
			return
		}
		if !*yes {
			write(application.Failure(id, "USER_SELECTION_REQUIRED", "Use upgrade --check to review availability, then pass --yes to upgrade."))
			return
		}
		if !filepath.IsAbs(app.Env("WARIGARI_PACKAGE_LAUNCH")) {
			if app.SupportsArchiveUpdates() {
				if cmd.Flags().Changed("target") {
					status := app.UpdateStatus(cmd.Context(), id)
					if !status.OK {
						write(status)
						return
					}
					release := status.Data.(updates.Status)
					if release.Latest == nil || *release.Latest != target {
						write(application.Failure(id, "PLAN_STALE", "The latest release differs from the reviewed target. Check for updates again."))
						return
					}
				}
				installed, err := app.AutoUpgradeArchive(cmd.Context())
				if err != nil {
					var fault *domain.Fault
					if errors.As(err, &fault) {
						write(application.Failure(id, fault.Code, fault.Message))
					} else {
						write(application.Failure(id, "IO_FAILED", err.Error()))
					}
					return
				}
				if installed == "" {
					write(app.UpdateStatus(cmd.Context(), id))
					return
				}
				write(application.Success(id, map[string]any{
					"installedVersion": warigari.Version(),
					"upgradedTo":       installed,
					"restartRequired":  true,
				}))
				return
			}
			write(application.Failure(id, "INSTALLATION_AMBIGUOUS", "For a direct binary, download the matching release archive, verify its checksum, stop the UI, and replace the executable manually."))
			return
		}
		result := app.UpdateStatus(cmd.Context(), id)
		if result.OK && cmd.Flags().Changed("target") {
			release := result.Data.(updates.Status)
			if release.Latest == nil || *release.Latest != target {
				write(application.Failure(id, "PLAN_STALE", "The latest release differs from the reviewed target. Check for updates again."))
				return
			}
		}
		if result.OK {
			result.Status = "planned"
		}
		write(result)
	}}
	upgrade.Flags().BoolVar(&check, "check", false, "Inspect release availability without installing")
	upgrade.Flags().StringVar(&target, "target", "", "Require the exact version returned by a previous update check")
	root.AddCommand(upgrade)
	root.AddCommand(&cobra.Command{Use: "__upgrade-lease", Hidden: true, Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) {
		id := application.ID("req")
		if !filepath.IsAbs(app.Env("WARIGARI_PACKAGE_LAUNCH")) {
			write(application.Failure(id, "INSTALLATION_AMBIGUOUS", "Run the installed package launcher to upgrade."))
			return
		}
		err := app.HoldUpgrade(cmd.Context(), cmd.InOrStdin(), func(backup *string) error {
			result := application.Success(id, map[string]any{"backupId": backup})
			result.Status = "accepted"
			write(result)
			return cmd.Context().Err()
		})
		if err != nil && cmd.Context().Err() == nil {
			var operation *storage.OperationError
			if errors.As(err, &operation) {
				result := application.Failure(id, operation.Fault.Code, operation.Fault.Message)
				result.Data = map[string]any{"operationId": operation.OperationID}
				write(result)
				return
			}
			var fault *domain.Fault
			if errors.As(err, &fault) {
				write(application.Failure(id, fault.Code, fault.Message))
				return
			}
			write(application.Failure(id, "STATE_LOCKED", "Resolve pending operations or unreadable state before upgrading."))
		}
	}})
	root.AddCommand(&cobra.Command{Use: "__verify-release", Hidden: true, Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) {
		id := application.ID("req")
		if err := httpui.VerifyAssets(frontend.Assets()); err != nil {
			write(application.Failure(id, "IO_FAILED", "The bundled UI does not match the installed executable."))
			return
		}
		write(application.Success(id, app.Version()))
	}})
	root.AddCommand(&cobra.Command{Use: "update-status", Short: "Return the current release observation as JSON data", Args: cobra.NoArgs, Run: func(cmd *cobra.Command, _ []string) {
		write(app.UpdateStatus(cmd.Context(), application.ID("req")))
	}})
}
