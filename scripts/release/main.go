// Command release creates local direct-install archives and checksums.
package main

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"os"
	"path/filepath"
	"strings"
	"time"

	"warigari"
)

type entry struct {
	File   string `json:"file"`
	SHA256 string `json:"sha256"`
}

func checksum(file string) (string, error) {
	input, err := os.Open(file)
	if err != nil {
		return "", err
	}
	defer input.Close()
	hash := sha256.New()
	if _, err = io.Copy(hash, input); err != nil {
		return "", err
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}

func archive(destination string, sources map[string]string, binary string, loginSetup []byte) error {
	file, err := os.OpenFile(destination, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer file.Close()
	output := zip.NewWriter(file)
	names := []string{binary, "LICENSE", "THIRD_PARTY_NOTICES.md", "INSTALL.md"}
	if loginSetup != nil {
		names = append(names, "LaunchAtSignIn.vbs", "Setup-Login.ps1")
	}
	for _, name := range names {
		header := &zip.FileHeader{
			Name: name, Method: zip.Deflate,
			Modified: time.Date(1980, time.January, 1, 0, 0, 0, 0, time.UTC),
		}
		mode := os.FileMode(0644)
		if name == binary {
			mode = 0755
		}
		header.SetMode(mode)
		contents := loginSetup
		if name != "Setup-Login.ps1" {
			var err error
			contents, err = os.ReadFile(sources[name])
			if err != nil {
				return err
			}
		}
		member, err := output.CreateHeader(header)
		if err != nil {
			return err
		}
		if _, err = member.Write(contents); err != nil {
			return err
		}
	}
	if err = output.Close(); err != nil {
		return err
	}
	return file.Sync()
}

func windowsSetup() ([]byte, error) {
	matcher, err := os.ReadFile("internal/adapters/httpui/windows_login_task_match.ps1")
	if err != nil {
		return nil, err
	}
	setup, err := os.ReadFile("scripts/release/setup-login.ps1")
	if err != nil {
		return nil, err
	}
	const marker = "# BEGIN WARIGARI TASK MATCHER"
	if strings.Count(string(setup), marker) != 1 {
		return nil, fmt.Errorf("expected one Windows task matcher marker")
	}
	return []byte(strings.Replace(string(setup), marker, string(matcher), 1)), nil
}

func prepare() error {
	var manifest struct{ Version string }
	raw, err := os.ReadFile("package.json")
	if err != nil {
		return err
	}
	if err = json.Unmarshal(raw, &manifest); err != nil || manifest.Version == "" || strings.ContainsAny(manifest.Version, "/\\:") {
		return fmt.Errorf("invalid release metadata")
	}
	directory := filepath.Join("dist", "release")
	if err = os.MkdirAll(directory, 0755); err != nil {
		return err
	}
	staging, err := os.MkdirTemp(directory, "staging-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(staging)
	loginSetup, err := windowsSetup()
	if err != nil {
		return err
	}
	files := []entry{}
	for _, t := range warigari.ReleaseTargets() {
		platform := t.Platform()
		binary := "warigari"
		if t.OS == "win32" {
			binary += ".exe"
		}
		name := t.ArchiveName(manifest.Version)
		output := filepath.Join(staging, name)
		sources := map[string]string{
			binary:    filepath.Join("dist", "platforms", platform, binary),
			"LICENSE": "LICENSE", "THIRD_PARTY_NOTICES.md": "THIRD_PARTY_NOTICES.md", "INSTALL.md": "docs/install.md",
		}
		var setup []byte
		if t.OS == "win32" {
			setup = loginSetup
			sources["LaunchAtSignIn.vbs"] = "internal/adapters/httpui/windows_login_launcher.vbs"
		}
		if err = archive(output, sources, binary, setup); err != nil {
			return err
		}
		digest, err := checksum(output)
		if err != nil {
			return err
		}
		files = append(files, entry{File: name, SHA256: digest})
	}
	var sums strings.Builder
	for _, f := range files {
		fmt.Fprintf(&sums, "%s  %s\n", f.SHA256, f.File)
	}
	if err = os.WriteFile(filepath.Join(staging, "SHA256SUMS"), []byte(sums.String()), 0644); err != nil {
		return err
	}
	index, err := json.MarshalIndent(map[string]any{"version": manifest.Version, "artifacts": files}, "", "  ")
	if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(staging, "index.json"), append(index, '\n'), 0644); err != nil {
		return err
	}
	destination := filepath.Join(directory, manifest.Version)
	if _, err = os.Stat(destination); err == nil {
		return fmt.Errorf("release directory already exists: %s", destination)
	}
	if err = os.Rename(staging, destination); err != nil {
		return err
	}
	fmt.Printf("Prepared %d direct-install archives and SHA-256 checksums at %s\n", len(files), destination)
	return nil
}
func main() {
	if err := prepare(); err != nil {
		log.Fatal(err)
	}
}
