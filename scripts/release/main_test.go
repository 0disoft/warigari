package main

import (
	"archive/zip"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

func TestWindowsLoginSetupInRelease(t *testing.T) {
	t.Chdir(filepath.Join("..", ".."))
	setup, err := windowsSetup()
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	sources := map[string]string{
		"warigari.exe": "LICENSE", "LICENSE": "LICENSE", "THIRD_PARTY_NOTICES.md": "THIRD_PARTY_NOTICES.md",
		"INSTALL.md": "docs/install.md", "LaunchAtSignIn.vbs": "internal/adapters/httpui/windows_login_launcher.vbs",
	}
	packaged := filepath.Join(root, "verified ZIP files")
	installed := filepath.Join(root, "existing installation")
	for _, directory := range []string{packaged, installed} {
		if err := os.Mkdir(directory, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, content := range [][]byte{nil, setup} {
		zipPath := filepath.Join(root, "release.zip")
		if err := archive(zipPath, sources, "warigari.exe", content); err != nil {
			t.Fatal(err)
		}
		reader, err := zip.OpenReader(zipPath)
		if err != nil {
			t.Fatal(err)
		}
		want := []string{"warigari.exe", "LICENSE", "THIRD_PARTY_NOTICES.md", "INSTALL.md"}
		if content != nil {
			want = append(want, "LaunchAtSignIn.vbs", "Setup-Login.ps1")
		}
		var names []string
		for _, member := range reader.File {
			names = append(names, member.Name)
			if member.Name == "LaunchAtSignIn.vbs" || member.Name == "Setup-Login.ps1" {
				raw, err := fs.ReadFile(reader, member.Name)
				if err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(packaged, member.Name), raw, 0600); err != nil {
					t.Fatal(err)
				}
			}
		}
		if err := reader.Close(); err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(names, want) {
			t.Fatalf("release contains %v, want %v", names, want)
		}
		if err := os.Remove(zipPath); err != nil {
			t.Fatal(err)
		}
	}
	if runtime.GOOS != "windows" {
		return
	}
	if err := os.WriteFile(filepath.Join(installed, "warigari.exe"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	program := filepath.Join(os.Getenv("SystemRoot"), "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	command := exec.CommandContext(t.Context(), program, "-NoProfile", "-NonInteractive", "-File",
		"scripts/release/setup-login.test.ps1", filepath.Join(packaged, "Setup-Login.ps1"), installed)
	if output, err := command.CombinedOutput(); err != nil {
		t.Fatalf("Windows setup failed: %v\n%s", err, output)
	}
}
