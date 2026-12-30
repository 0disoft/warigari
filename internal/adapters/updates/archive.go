package updates

import (
	"archive/zip"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"warigari"
	"warigari/internal/domain"
)

const (
	githubReleaseList = "https://api.github.com/repos/0disoft/warigari/releases?per_page=20"
	githubDownloads   = "https://github.com/0disoft/warigari/releases/download"
	maxArchiveSize    = 128 << 20
)

type releaseCacheEntry struct {
	etag     string
	releases []githubRelease
}

var (
	releaseCacheMu sync.Mutex
	releaseCache   = map[string]releaseCacheEntry{}
)

func fetchReleases(ctx context.Context, client *http.Client, endpoint string) ([]githubRelease, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, domain.Fail("NETWORK_FAILED", "Update metadata could not be requested.")
	}
	req.Header.Set("Accept", "application/json")
	releaseCacheMu.Lock()
	cached, hasCached := releaseCache[endpoint]
	releaseCacheMu.Unlock()
	if hasCached && cached.etag != "" {
		req.Header.Set("If-None-Match", cached.etag)
	}
	response, err := client.Do(req)
	if err != nil {
		return nil, releaseTransferError(err, "The update registry could not be reached.")
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusNotModified && hasCached {
		return cached.releases, nil
	}
	if response.StatusCode == http.StatusNotFound {
		return nil, missing
	}
	if response.StatusCode != http.StatusOK {
		return nil, domain.Fail("NETWORK_FAILED", "The registry did not return update metadata.")
	}
	var releases []githubRelease
	if err := decodeReleaseMetadata(response.Body, &releases); err != nil {
		return nil, err
	}
	if releases == nil {
		return nil, domain.Fail("SCHEMA_INVALID", "GitHub returned null instead of a release list.")
	}
	if etag := strings.TrimSpace(response.Header.Get("ETag")); etag != "" {
		releaseCacheMu.Lock()
		releaseCache[endpoint] = releaseCacheEntry{etag: etag, releases: releases}
		releaseCacheMu.Unlock()
	}
	return releases, nil
}

type releaseAsset struct {
	Name   string `json:"name"`
	State  string `json:"state"`
	Size   int64  `json:"size"`
	Digest string `json:"digest"`
}

type githubRelease struct {
	Tag        string         `json:"tag_name"`
	Draft      bool           `json:"draft"`
	Prerelease bool           `json:"prerelease"`
	Assets     []releaseAsset `json:"assets"`
}

type ArchiveUpdate struct {
	version string
	path    string
	size    int64
	digest  [sha256.Size]byte
}

func CheckArchive(ctx context.Context, installed, osName, arch string) (Status, *ArchiveUpdate, error) {
	return checkArchive(ctx, githubReleaseList, installed, osName, arch)
}

func checkArchive(ctx context.Context, endpoint, installed, osName, arch string) (Status, *ArchiveUpdate, error) {
	status := Status{Installed: installed, State: "unpublished", CheckedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	local := parseVersion(installed)
	if local == nil {
		return status, nil, domain.Fail("SCHEMA_INVALID", "The installed build version is invalid.")
	}
	target, supported := matchReleaseTarget(warigari.ReleaseTargets(), osName, arch)
	if !supported {
		return status, nil, domain.Fail("PLATFORM_UNSUPPORTED", "This OS and CPU have no Warigari release archive.")
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	releases, err := fetchReleases(ctx, client, endpoint)
	if err != nil {
		if errors.Is(err, missing) {
			err = domain.Fail("NETWORK_FAILED", "The Warigari GitHub release list is unavailable.")
		}
		return status, nil, err
	}
	var selected *githubRelease
	var selectedVersion []string
	for i := range releases {
		release := &releases[i]
		version := parseVersion(strings.TrimPrefix(release.Tag, "v"))
		if release.Draft || !strings.HasPrefix(release.Tag, "v") || version == nil || release.Prerelease != (version[4] != "") {
			continue
		}
		if local[4] == "" && release.Prerelease {
			status.State = "prerelease-only"
			continue
		}
		if selected == nil || compare(version, selectedVersion) > 0 {
			selected, selectedVersion = release, version
		}
	}
	if selected == nil {
		return status, nil, nil
	}
	version := strings.TrimPrefix(selected.Tag, "v")
	status.Latest = &version
	switch cmp := compare(selectedVersion, local); {
	case cmp < 0:
		status.State = "ahead"
		return status, nil, nil
	case cmp == 0:
		status.State = "current"
		return status, nil, nil
	}
	name := target.ArchiveName(version)
	for _, asset := range selected.Assets {
		if asset.Name != name || asset.State != "uploaded" {
			continue
		}
		digest, err := hex.DecodeString(strings.TrimPrefix(asset.Digest, "sha256:"))
		if err != nil || !strings.HasPrefix(asset.Digest, "sha256:") || len(digest) != sha256.Size || asset.Size <= 0 || asset.Size > maxArchiveSize {
			return status, nil, domain.Fail("SCHEMA_INVALID", "The release archive lacks a valid GitHub SHA-256 digest or size.")
		}
		status.State = "available"
		return status, &ArchiveUpdate{
			version: version,
			path:    "/" + url.PathEscape(selected.Tag) + "/" + url.PathEscape(name),
			size:    asset.Size,
			digest:  [sha256.Size]byte(digest),
		}, nil
	}
	return status, nil, domain.Fail("DEPENDENCY_MISSING", "The matching GitHub release archive is not available yet.")
}

// Stage writes only the validated executable beside the installed one, on the same volume.
func (u *ArchiveUpdate) Stage(ctx context.Context, target, osName string) (string, error) {
	client := &http.Client{CheckRedirect: githubAssetRedirect}
	return u.stage(ctx, client, githubDownloads+u.path, target, osName)
}

func githubAssetRedirect(req *http.Request, via []*http.Request) error {
	switch req.URL.Host {
	case "release-assets.githubusercontent.com", "objects.githubusercontent.com":
		if req.URL.Scheme == "https" && req.URL.User == nil && len(via) < 3 {
			return nil
		}
	}
	return http.ErrUseLastResponse
}

func (u *ArchiveUpdate) stage(ctx context.Context, client *http.Client, address, target, osName string) (string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return "", err
	}
	response, err := client.Do(req)
	if err != nil {
		return "", releaseTransferError(err, "The GitHub release archive could not be downloaded.")
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", domain.Fail("NETWORK_FAILED", "GitHub did not return the release archive.")
	}
	download, err := os.CreateTemp("", "warigari-release-*.zip")
	if err != nil {
		return "", domain.Fail("IO_FAILED", "A temporary release archive could not be created.")
	}
	defer os.Remove(download.Name())
	defer download.Close()
	hash := sha256.New()
	count, err := io.Copy(io.MultiWriter(download, hash), io.LimitReader(response.Body, u.size+1))
	if err != nil {
		var fileErr *os.PathError
		if errors.As(err, &fileErr) && fileErr.Op == "write" {
			return "", domain.Fail("IO_FAILED", "The downloaded archive could not be written to temporary storage.")
		}
		return "", releaseTransferError(err, "The release archive response could not be read completely.")
	}
	if count != u.size || !bytes.Equal(hash.Sum(nil), u.digest[:]) {
		return "", domain.Fail("SCHEMA_INVALID", "The release archive does not match the GitHub SHA-256 digest and size.")
	}
	reader, err := zip.NewReader(download, count)
	if err != nil {
		return "", domain.Fail("SCHEMA_INVALID", "The verified release archive could not be opened.")
	}
	memberName, suffix := "warigari", ""
	if osName == "windows" {
		memberName, suffix = "warigari.exe", ".exe"
	}
	var member *zip.File
	for _, file := range reader.File {
		if file.Name == memberName {
			if member != nil || !file.Mode().IsRegular() || file.UncompressedSize64 == 0 || file.UncompressedSize64 > maxArchiveSize {
				return "", domain.Fail("SCHEMA_INVALID", "The release archive has an invalid executable entry.")
			}
			member = file
		}
	}
	if member == nil {
		return "", domain.Fail("SCHEMA_INVALID", "The release archive does not contain the expected executable.")
	}
	input, err := member.Open()
	if err != nil {
		return "", err
	}
	defer input.Close()
	output, err := os.CreateTemp(filepath.Dir(target), ".warigari-update-*"+suffix)
	if err != nil {
		return "", domain.Fail("IO_FAILED", "The installation directory cannot be written. Choose a user-writable installation path.")
	}
	keep := false
	defer func() {
		if !keep {
			_ = output.Close()
			_ = os.Remove(output.Name())
		}
	}()
	if err := extractExecutable(output, input, member.UncompressedSize64); err != nil {
		return "", err
	}
	if err := errors.Join(output.Chmod(0700), output.Sync(), output.Close()); err != nil {
		return "", domain.Fail("IO_FAILED", "The executable could not be prepared for installation.")
	}
	keep = true
	return output.Name(), nil
}

func extractExecutable(output *os.File, input io.Reader, size uint64) error {
	count, err := io.Copy(output, io.LimitReader(input, int64(size)+1))
	var fileErr *os.PathError
	if errors.As(err, &fileErr) {
		return domain.Fail("IO_FAILED", "The release executable could not be read from temporary storage or written to the installation directory.")
	}
	if err != nil || uint64(count) != size {
		return domain.Fail("SCHEMA_INVALID", "The release executable did not decompress completely.")
	}
	return nil
}

func (u *ArchiveUpdate) Version() string { return u.version }
