package fileops

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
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

func TestBindingInspectionCountsStructureAcrossReadBatches(t *testing.T) {
	dir := t.TempDir()
	// Use a small remaining budget and more than one directory read.
	for i := range 520 {
		if err := os.WriteFile(filepath.Join(dir, strconv.Itoa(i)+".bin"), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	read := func(binding bool) ([]os.DirEntry, error) {
		t.Helper()
		f, err := os.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		return readInspectionEntries(context.Background(), f, 1, binding)
	}
	if err := os.Mkdir(filepath.Join(dir, "child"), 0700); err != nil {
		t.Fatal(err)
	}
	if entries, err := read(true); err != nil || len(entries) != 1 || entries[0].Name() != "child" {
		t.Fatalf("binding inspection missed structural entry: %v, %v", entries, err)
	}
	if _, err := read(false); err == nil {
		t.Fatal("a relocation must still count regular files")
	}
	if err := os.WriteFile(filepath.Join(dir, ".warigari"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := read(true); err == nil {
		t.Fatal("binding inspection skipped a reserved entry")
	}
}

func TestInspectSkipsMassiveGeneratedDirectoriesInsideRepositories(t *testing.T) {
	base := t.TempDir()
	repo := filepath.Join(base, "app")
	if err := os.MkdirAll(filepath.Join(repo, "node_modules", "pkg"), 0700); err != nil {
		t.Fatal(err)
	}
	if output, err := exec.Command("git", "init", "--template=", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, output)
	}
	root, err := os.OpenRoot(base)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	first, err := Inspect(context.Background(), root, "app")
	if err != nil {
		t.Fatalf("Inspect failed: %v", err)
	}
	// Adding transient cache files inside node_modules should not invalidate move evidence.
	if err := os.WriteFile(filepath.Join(repo, "node_modules", "pkg", "transient.js"), []byte("x"), 0600); err != nil {
		t.Fatal(err)
	}
	second, err := Inspect(context.Background(), root, "app")
	if err != nil {
		t.Fatalf("Inspect second pass failed: %v", err)
	}
	if first.Evidence != second.Evidence || first.Repositories != 1 {
		t.Fatalf("expected stable evidence across node_modules changes: %+v vs %+v", first, second)
	}
}

func TestLockedFolderOnWindowsReturnsActionableMessage(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("Windows file locking test")
	}
	base := t.TempDir()
	dir := filepath.Join(base, "locked-project")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	handle, err := os.Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer handle.Close()
	root, err := os.OpenRoot(base)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	id, err := ID(root, "locked-project")
	if err != nil {
		t.Fatal(err)
	}
	err = Move(root, "locked-project", "renamed-project", id)
	if err == nil {
		t.Fatal("expected Move to fail while directory handle is held open")
	}
	if !strings.Contains(err.Error(), "open in another application") {
		t.Fatalf("expected actionable lock message, got: %v", err)
	}
}
