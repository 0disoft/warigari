package gitclient

import (
	"context"
	"testing"
)

func TestRepositoryCommandsDisableLocalFilesystemMonitoring(t *testing.T) {
	root := t.TempDir()
	fixtureGit(t, root, "init", "--template=", "--initial-branch=main")
	fixtureGit(t, root, "config", "--local", "core.fsmonitor", "true")

	client := New()
	effective, err := client.Git(context.Background(), root, "config", "--get", "core.fsmonitor")
	if err != nil || string(effective) != "false" {
		t.Fatalf("expected filesystem monitoring to be disabled for the command, got %q (%v)", effective, err)
	}
	configured := fixtureGit(t, root, "config", "--local", "--get", "core.fsmonitor")
	if configured != "true" {
		t.Fatalf("repository configuration was modified: %q", configured)
	}
}
