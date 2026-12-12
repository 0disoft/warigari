package application

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestEnvironmentInstallPreservesExpiredDeadline(t *testing.T) {
	dir := t.TempDir()
	manager := filepath.Join(dir, "mise")
	if err := os.WriteFile(manager, nil, 0600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	if err := New().installRuntime(ctx, manager, dir, "node", "22.14.0"); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("lost deadline: %v", err)
	}
}
