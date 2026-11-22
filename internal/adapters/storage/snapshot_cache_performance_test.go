package storage

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"warigari/internal/domain"
)

func TestCurrentSnapshotCacheDecodesIndependentViewsAndRevalidatesChanges(t *testing.T) {
	s, _, workspace := registeredFixture(t)
	ctx := context.Background()
	first, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	first.Snapshot.Catalog.Workspaces[0].Name = "In-memory edit"
	*first.Snapshot.Local.ActiveID = domain.ID("ws")
	second, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if second.Snapshot.Catalog.Workspaces[0].Name != "Default" || *second.Snapshot.Local.ActiveID != workspace {
		t.Fatal("a caller's edits changed the next state view")
	}
	name := filepath.Join(s.Directory, "state.json")
	info, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	second.Snapshot.Local.Revision = domain.Hash("incorrect checksum")
	changed, err := domain.Encode(second.Snapshot)
	if err != nil || int64(len(changed)) != info.Size() {
		t.Fatalf("snapshot fixture did not preserve byte length: %v", err)
	}
	if err := os.WriteFile(name, changed, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(name, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	_, err = s.Load(ctx)
	requireCode(t, err, "SCHEMA_INVALID")
	if persisted, err := os.ReadFile(name); err != nil || !bytes.Equal(persisted, changed) {
		t.Fatalf("invalid state was changed: %v", err)
	}
}
