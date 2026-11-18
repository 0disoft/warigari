package fileops

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestNativeRenameNeverReplacesAnExistingEmptyDirectory(t *testing.T) {
	base := t.TempDir()
	_ = os.Mkdir(filepath.Join(base, "source"), 0700)
	_ = os.Mkdir(filepath.Join(base, "target"), 0700)
	root, err := os.OpenRoot(base)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	source, _ := ID(root, "source")
	target, _ := ID(root, "target")
	if err = Move(root, "source", "target", source); err == nil {
		t.Fatal("native move replaced an occupied empty directory")
	}
	a, _ := ID(root, "source")
	b, _ := ID(root, "target")
	if a != source || b != target {
		t.Fatal("occupied directory identities changed")
	}
	if err = Move(root, "source", "new", source); err != nil {
		t.Fatal(err)
	}
	moved, _ := ID(root, "new")
	if moved != source {
		t.Fatal("successful rename lost native identity")
	}
}
func TestLinksAndRootPathsCannotBeMoved(t *testing.T) {
	root, err := os.OpenRoot(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, p := range []string{".", "../outside", "/outside", "a/../b", ".git/hooks"} {
		if err = Move(root, p, "new", "unknown"); err == nil {
			t.Fatal("unsafe source accepted", p)
		}
	}
	if runtime.GOOS != "windows" {
		outside := t.TempDir()
		_ = root.Symlink(outside, "link")
		if _, err = Inspect(context.Background(), root, "link"); err == nil {
			t.Fatal("source link was followed")
		}
	}
}

func TestCrossVolumeRenameDoesNotCopyOrRemoveTheSource(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("disposable second volume fixture uses Linux shared memory")
	}
	base := t.TempDir()
	other, err := os.MkdirTemp("/dev/shm", "warigari-fileops-")
	if err != nil {
		t.Skip("a writable second temporary volume is unavailable")
	}
	defer os.RemoveAll(other)
	source, err := os.OpenRoot(base)
	if err != nil {
		t.Fatal(err)
	}
	defer source.Close()
	target, err := os.OpenRoot(other)
	if err != nil {
		t.Fatal(err)
	}
	defer target.Close()
	if err = source.Mkdir("source", 0700); err != nil {
		t.Fatal(err)
	}
	a, _ := ID(source, "source")
	b, _ := ID(target, ".")
	if Volume(a) == Volume(b) {
		t.Skip("temporary locations share a volume")
	}
	if err = renameExclusive(source, "source", target, "target", a); err == nil {
		t.Fatal("cross-volume rename unexpectedly succeeded")
	}
	if current, err := ID(source, "source"); err != nil || current != a {
		t.Fatal("cross-volume failure changed the original directory")
	}
	if _, err = target.Lstat("target"); !os.IsNotExist(err) {
		t.Fatal("cross-volume failure created a destination copy")
	}
}
