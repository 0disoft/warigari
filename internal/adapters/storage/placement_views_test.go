package storage

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestPlacementViewsRejectReplacementDirectory(t *testing.T) {
	ctx := context.Background()
	store, root, workspace := registeredFixture(t)
	id := addCategory(t, store, workspace, "Group", nil)

	check := func(verified bool) {
		t.Helper()
		catalog, err := store.Catalog(ctx, workspace)
		if err != nil {
			t.Fatal(err)
		}
		row := catalog["categories"].([]any)[0].(map[string]any)
		if row["id"] != id || row["identityVerified"] != verified || row["unapplied"] != !verified {
			t.Fatalf("unexpected catalog placement: %+v", row)
		}
		status, err := store.SyncStatus(ctx)
		if err != nil {
			t.Fatal(err)
		}
		pending := status["pendingPlacements"].([]any)
		if verified && len(pending) != 0 {
			t.Fatalf("verified placement was pending: %+v", pending)
		}
		if !verified && (len(pending) != 1 || pending[0].(map[string]any)["entityId"] != id) {
			t.Fatalf("replacement was not reported as pending: %+v", pending)
		}
	}

	check(true)
	original := filepath.Join(root, "Group")
	if err := os.Rename(original, filepath.Join(root, "Original")); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(original, 0700); err != nil {
		t.Fatal(err)
	}
	check(false)
}
