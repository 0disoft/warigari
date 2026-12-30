package updates

import (
	"archive/zip"
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
	"warigari/internal/domain"
)

func TestArchiveReleaseChannelAndPlatform(t *testing.T) {
	const name = "warigari-0.2.0-dev.10-win32-arm64.zip"
	digest := sha256.Sum256([]byte("release"))
	assets := []releaseAsset{{Name: name, State: "uploaded", Size: 7, Digest: fmt.Sprintf("sha256:%x", digest)}}
	releases := []githubRelease{
		{Tag: "v0.2.0-dev.9", Prerelease: true},
		{Tag: "v1.0.0", Draft: true},
		{Tag: "v0.1.0"},
		{Tag: "v0.2.0-dev.10", Prerelease: true, Assets: assets},
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_ = json.NewEncoder(w).Encode(releases)
	}))
	defer server.Close()

	status, update, err := checkArchive(t.Context(), server.URL, "0.1.0-dev.0", "windows", "arm64")
	if err != nil || status.State != "available" || update == nil || update.path != "/v0.2.0-dev.10/"+name || update.digest != digest {
		t.Fatalf("preview release = %+v, %+v, %v", status, update, err)
	}
	status, update, err = checkArchive(t.Context(), server.URL, "0.1.0", "windows", "arm64")
	if err != nil || status.State != "current" || update != nil {
		t.Fatalf("stable release = %+v, %+v, %v", status, update, err)
	}
	status, update, err = checkArchive(t.Context(), server.URL, "0.3.0-dev.0", "windows", "arm64")
	if err != nil || status.State != "ahead" || update != nil {
		t.Fatalf("newer local release = %+v, %+v, %v", status, update, err)
	}
	if _, update, err = checkArchive(t.Context(), server.URL, "0.1.0-dev.0", "windows", "amd64"); update != nil || err == nil {
		t.Fatalf("unavailable platform = %+v, %v", update, err)
	}
}

func TestArchiveStagesOnlyVerifiedExecutable(t *testing.T) {
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	member, err := writer.Create("warigari.exe")
	if err != nil {
		t.Fatal(err)
	}
	contents := []byte("new executable")
	if _, err := member.Write(contents); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write(archive.Bytes())
	}))
	defer server.Close()

	target := filepath.Join(t.TempDir(), "keep this name.exe")
	if err := os.WriteFile(target, []byte("existing executable"), 0700); err != nil {
		t.Fatal(err)
	}
	update := ArchiveUpdate{size: int64(archive.Len())}
	if staged, err := update.stage(t.Context(), server.Client(), server.URL, target, "windows"); err == nil || staged != "" {
		t.Fatalf("archive with wrong digest was staged: %q, %v", staged, err)
	}
	entries, err := os.ReadDir(filepath.Dir(target))
	if err != nil || len(entries) != 1 {
		t.Fatalf("failed download left files: %v, %v", entries, err)
	}

	update.digest = sha256.Sum256(archive.Bytes())
	if staged, err := update.stage(t.Context(), server.Client(), server.URL, target, "linux"); err == nil || staged != "" {
		t.Fatalf("archive with a Windows executable staged on Linux: %q, %v", staged, err)
	}
	staged, err := update.stage(t.Context(), server.Client(), server.URL, target, "windows")
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(staged)
	if err != nil || !bytes.Equal(raw, contents) || filepath.Dir(staged) != filepath.Dir(target) || filepath.Ext(staged) != ".exe" {
		t.Fatalf("staged file = %q, %q, %v", staged, raw, err)
	}
	raw, err = os.ReadFile(target)
	if err != nil || string(raw) != "existing executable" {
		t.Fatalf("installed file was changed during staging: %q, %v", raw, err)
	}
}

func TestArchiveDiscardsPartialExecutableOnMemberChecksumFailure(t *testing.T) {
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	member, err := writer.CreateHeader(&zip.FileHeader{Name: "warigari", Method: zip.Store})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.WriteString(member, "new executable contents"); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	raw := archive.Bytes()
	reader, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	offset, err := reader.File[0].DataOffset()
	if err != nil {
		t.Fatal(err)
	}
	// Preserve the published archive digest check, but make the member's CRC fail during extraction.
	raw[offset] ^= 1
	update := ArchiveUpdate{size: int64(len(raw)), digest: sha256.Sum256(raw)}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write(raw) }))
	defer server.Close()

	directory := t.TempDir()
	target := filepath.Join(directory, "warigari")
	const original = "previous executable contents"
	if err := os.WriteFile(target, []byte(original), 0700); err != nil {
		t.Fatal(err)
	}
	staged, err := update.stage(t.Context(), server.Client(), server.URL, target, "linux")
	var fault *domain.Fault
	if staged != "" || !errors.As(err, &fault) || fault.Code != "SCHEMA_INVALID" {
		t.Fatalf("corrupt member returned staged=%q, err=%v", staged, err)
	}
	got, err := os.ReadFile(target)
	if err != nil || string(got) != original {
		t.Fatalf("installed executable changed: %q, %v", got, err)
	}
	entries, err := os.ReadDir(directory)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 1 || entries[0].Name() != filepath.Base(target) {
		t.Fatalf("partial executable left alongside the installation: %v", entries)
	}
}

func TestArchiveReplacementKeepsTheLaunchPathWhileRunning(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "the login launch path.exe")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	binary, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, binary, 0755); err != nil {
		t.Fatal(err)
	}
	identity, err := os.Lstat(target)
	if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, target, "-test.run=^TestArchiveReplacementChild$")
	cmd.Env = append(os.Environ(), "WARIGARI_TEST_RUNNING_ARCHIVE=1")
	input, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	output, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	waited := false
	defer func() {
		if !waited {
			_ = input.Close()
			_ = cmd.Wait()
		}
	}()
	if ready, err := bufio.NewReader(output).ReadString('\n'); err != nil || ready != "ready\n" {
		t.Fatalf("test process did not start: %q, %v", ready, err)
	}
	staged := filepath.Join(dir, "staged.exe")
	if err := os.WriteFile(staged, []byte("next application"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := PublishExecutable(target, staged, identity, "0.1.0"); err != nil {
		t.Fatal(err)
	}
	if raw, err := os.ReadFile(target); err != nil || string(raw) != "next application" {
		t.Fatalf("login launch path = %q, %v", raw, err)
	}
	_, err = io.WriteString(input, "keep running")
	if err != nil {
		t.Fatal(err)
	}
	_ = input.Close()
	err = cmd.Wait()
	waited = true
	if err != nil {
		t.Fatal(err)
	}
}

func TestArchiveReplacementChild(t *testing.T) {
	if os.Getenv("WARIGARI_TEST_RUNNING_ARCHIVE") != "1" {
		return
	}
	fmt.Println("ready")
	raw, err := io.ReadAll(os.Stdin)
	if err != nil || string(raw) != "keep running" {
		t.Fatalf("expected the original process to stay available: %q, %v", raw, err)
	}
}

func TestArchiveReplacementRestoresOriginalAfterFailedMove(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "warigari.exe")
	original := []byte("old executable")
	if err := os.WriteFile(target, original, 0700); err != nil {
		t.Fatal(err)
	}
	if err := replaceExecutable(target, filepath.Join(dir, "missing-stage.exe"), "0.1.0"); err == nil {
		t.Fatal("replacement succeeded without a staged executable")
	}
	if data, err := os.ReadFile(target); err != nil || !bytes.Equal(data, original) {
		t.Fatalf("original launch path was not restored: %q, %v", data, err)
	}
}

func TestExecutableExtractionDistinguishesStorageFailureFromTruncation(t *testing.T) {
	output, err := os.CreateTemp(t.TempDir(), "stage")
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()
	var fault *domain.Fault
	if err := extractExecutable(output, bytes.NewBufferString("abc"), 4); !errors.As(err, &fault) || fault.Code != "SCHEMA_INVALID" {
		t.Fatalf("truncated executable: %v", err)
	}
	if err := output.Close(); err != nil {
		t.Fatal(err)
	}
	if err := extractExecutable(output, bytes.NewBufferString("abcd"), 4); !errors.As(err, &fault) || fault.Code != "IO_FAILED" {
		t.Fatalf("failed local write: %v", err)
	}
}

func TestArchiveRejectsNullWithoutReplacingCachedReleases(t *testing.T) {
	var recovered atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("If-None-Match") {
		case "":
			w.Header().Set("ETag", `"valid"`)
			_, _ = io.WriteString(w, `[{"tag_name":"v1.0.0"}]`)
		case `"valid"`:
			if recovered.Load() {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("ETag", `"invalid"`)
			_, _ = io.WriteString(w, "null")
		default:
			t.Errorf("invalid cached ETag: %s", r.Header.Get("If-None-Match"))
			w.WriteHeader(http.StatusNotModified)
		}
	}))
	defer server.Close()
	defer func() {
		releaseCacheMu.Lock()
		delete(releaseCache, server.URL)
		releaseCacheMu.Unlock()
	}()
	check := func() (Status, *ArchiveUpdate, error) {
		return checkArchive(t.Context(), server.URL, "1.0.0", "linux", "amd64")
	}
	if status, _, err := check(); err != nil || status.State != "current" {
		t.Fatalf("initial check: %+v, %v", status, err)
	}
	for range 2 {
		status, update, err := check()
		var fault *domain.Fault
		if !errors.As(err, &fault) || fault.Code != "SCHEMA_INVALID" || update != nil {
			t.Fatalf("null release list: %+v, %v", status, err)
		}
	}
	recovered.Store(true)
	if status, _, err := check(); err != nil || status.State != "current" {
		t.Fatalf("reusing last valid release list: %+v, %v", status, err)
	}
}

func TestArchiveAllowsEmptyReleaseList(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = io.WriteString(w, "[]")
	}))
	defer server.Close()
	status, update, err := checkArchive(t.Context(), server.URL, "1.0.0", "linux", "amd64")
	if err != nil || status.State != "unpublished" || update != nil {
		t.Fatalf("empty release list: %+v, %v", status, err)
	}
}
