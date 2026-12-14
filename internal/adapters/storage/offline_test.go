package storage

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestOfflineArchive(t *testing.T) {
	s, dir, ws, id, _ := handoffFixture(t)
	ctx := t.Context()
	temp := t.TempDir()
	full := filepath.Join(temp, "full.warigari")
	delta := filepath.Join(temp, "increment.warigari")
	if err := os.WriteFile(filepath.Join(dir, "private.txt"), []byte("untracked"), 0600); err != nil {
		t.Fatal(err)
	}
	export := func(out, base string) OfflinePackage {
		t.Helper()
		p, err := s.ExportOffline(ctx, ws, []string{id}, out, base, "", environmentFixtureTools())
		if err != nil || p.Review == "" {
			t.Fatalf("preview %v %+v", err, p)
		}
		if _, err = os.Stat(out); !os.IsNotExist(err) {
			t.Fatal("preview wrote output")
		}
		p, err = s.ExportOffline(ctx, ws, []string{id}, out, base, p.Review, environmentFixtureTools())
		if err != nil || !p.Written {
			t.Fatalf("export %v %+v", err, p)
		}
		return p
	}
	first := export(full, "")
	if first.Estimated <= 0 || !*first.Environments[id].Dirty {
		t.Fatal(first)
	}
	if _, err := s.ExportOffline(ctx, ws, []string{id}, full, "", first.Review, environmentFixtureTools()); err == nil {
		t.Fatal("overwrote package")
	}
	same := export(filepath.Join(temp, "same.warigari"), full)
	if same.Estimated != 0 || same.Objects[0].Parent != first.Objects[0].Commit {
		t.Fatal(same)
	}
	gitFixture(t, dir, "commit", "--allow-empty", "-m", "second")
	next := export(delta, full)
	if next.Objects[0].Parent != first.Objects[0].Commit {
		t.Fatal(next)
	}
	unexpected := func(context.Context, OfflinePackage) error { t.Fatal("unverified package"); return nil }
	if err := s.OpenOffline(ctx, delta, "", unexpected); err == nil {
		t.Fatal("missing prerequisite")
	}
	target, _ := fixtureStore(t)
	err := target.OpenOffline(ctx, delta, full, func(ctx context.Context, p OfflinePackage) error {
		preview, err := target.ImportOffline(ctx, p, "")
		if err != nil {
			return err
		}
		applied, err := target.ImportOffline(ctx, p, preview.Review)
		if err != nil {
			return err
		}
		if !applied.Applied || applied.Repositories != 1 {
			t.Fatal(applied)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(full)
	if err != nil {
		t.Fatal(err)
	}
	raw[len(raw)/3] ^= 1
	if err = os.WriteFile(full, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err = s.OpenOffline(ctx, full, "", unexpected); err == nil {
		t.Fatal("accepted corruption")
	}
}
