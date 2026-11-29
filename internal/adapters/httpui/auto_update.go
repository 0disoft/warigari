package httpui

import (
	"context"
	"fmt"
	"io"
	"time"
	"warigari/internal/application"
)

const archiveUpdateInterval = 15 * time.Minute

func runArchiveUpdates(ctx context.Context, app *application.Service, diagnostics io.Writer) {
	ticker := time.NewTicker(archiveUpdateInterval)
	defer ticker.Stop()
	for ctx.Err() == nil {
		version, err := app.AutoUpgradeArchive(ctx)
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			_, _ = fmt.Fprintf(diagnostics, "Warigari archive update deferred: %v\n", err)
		}
		if version != "" {
			_, _ = fmt.Fprintf(diagnostics, "Warigari %s was installed and will run on the next launch.\n", version)
			return
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
