// Package updates reads release metadata from the package registry.
package updates

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"warigari"
	"warigari/internal/domain"
)

const DefaultRegistry = "https://registry.npmjs.org"

var versionPattern = regexp.MustCompile(`^(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(?:-([0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*))?(?:\+[0-9A-Za-z-]+(?:\.[0-9A-Za-z-]+)*)?$`)
var numeric = regexp.MustCompile(`^[0-9]+$`)

type Status struct {
	Installed       string  `json:"installedVersion"`
	Latest          *string `json:"latestVersion"`
	State           string  `json:"state"`
	CheckedAt       string  `json:"checkedAt"`
	Previous        string  `json:"previousVersion,omitempty"`
	BackupID        *string `json:"backupId,omitempty"`
	RestartRequired bool    `json:"restartRequired,omitempty"`
}

func registry(override string) (string, error) {
	if override == "" || strings.TrimRight(override, "/") == DefaultRegistry {
		return DefaultRegistry, nil
	}
	parsed, err := url.Parse(override)
	if err == nil && parsed.Scheme == "http" && parsed.User == nil && (parsed.Path == "" || parsed.Path == "/") && parsed.RawQuery == "" && parsed.Fragment == "" && parsed.Port() != "" {
		if ip := net.ParseIP(parsed.Hostname()); ip != nil && ip.IsLoopback() {
			return strings.TrimRight(override, "/"), nil
		}
	}
	return "", domain.Fail("INVALID_ARGUMENT", "Use the public Warigari registry or an explicit loopback registry for local release testing.")
}

func compareNumber(a, b string) int {
	if len(a) < len(b) {
		return -1
	}
	if len(a) > len(b) {
		return 1
	}
	return strings.Compare(a, b)
}
func parseVersion(value string) []string {
	if len(value) > 128 {
		return nil
	}
	parts := versionPattern.FindStringSubmatch(value)
	if len(parts) == 0 {
		return nil
	}
	for _, part := range strings.Split(parts[4], ".") {
		if numeric.MatchString(part) && len(part) > 1 && part[0] == '0' {
			return nil
		}
	}
	return parts
}

func CrossesMajor(installed, target string) bool {
	from, to := parseVersion(installed), parseVersion(target)
	return from != nil && to != nil && from[1] != to[1]
}

func compare(a, b []string) int {
	for i := 1; i <= 3; i++ {
		if n := compareNumber(a[i], b[i]); n != 0 {
			return n
		}
	}
	if a[4] == b[4] {
		return 0
	}
	if a[4] == "" {
		return 1
	}
	if b[4] == "" {
		return -1
	}
	first, second := strings.Split(a[4], "."), strings.Split(b[4], ".")
	for i := 0; i < len(first) && i < len(second); i++ {
		left, right := first[i], second[i]
		ln, rn := numeric.MatchString(left), numeric.MatchString(right)
		if ln && rn {
			if n := compareNumber(left, right); n != 0 {
				return n
			}
			continue
		}
		if ln != rn {
			if ln {
				return -1
			}
			return 1
		}
		if n := strings.Compare(left, right); n != 0 {
			return n
		}
	}
	return len(first) - len(second)
}

var missing = errors.New("registry entry not found")

func releaseTransferError(err error, message string) error {
	if errors.Is(err, context.Canceled) {
		return domain.Fail("CANCELLED", "The update request was cancelled.")
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return domain.Fail("NETWORK_FAILED", "The update request timed out.")
	}
	return domain.Fail("NETWORK_FAILED", message)
}

func decodeReleaseMetadata(body io.Reader, data any) error {
	raw, err := io.ReadAll(io.LimitReader(body, 512*1024+1))
	if err != nil {
		return releaseTransferError(err, "The release metadata response could not be read completely.")
	}
	if len(raw) > 512*1024 || json.Unmarshal(raw, data) != nil {
		return domain.Fail("SCHEMA_INVALID", "Release metadata is invalid or exceeds its size limit.")
	}
	return nil
}

const metadataTimeout = 8 * time.Second

func newMetadataClient() *http.Client {
	return &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}

// A 304 is usable only when the caller supplied a validator for cached data.
func getMetadata(ctx context.Context, client *http.Client, address, etag string, data any) (newETag string, notModified bool, err error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
	if err != nil {
		return "", false, domain.Fail("NETWORK_FAILED", "Update metadata could not be requested.")
	}
	req.Header.Set("Accept", "application/json")
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	response, err := client.Do(req)
	if err != nil {
		return "", false, releaseTransferError(err, "The update registry could not be reached.")
	}
	defer response.Body.Close()
	switch response.StatusCode {
	case http.StatusNotModified:
		if etag != "" {
			return etag, true, nil
		}
	case http.StatusNotFound:
		return "", false, missing
	case http.StatusOK:
		if err := decodeReleaseMetadata(response.Body, data); err != nil {
			return "", false, err
		}
		return strings.TrimSpace(response.Header.Get("ETag")), false, nil
	}
	return "", false, domain.Fail("NETWORK_FAILED", "The registry did not return update metadata.")
}

func get(ctx context.Context, client *http.Client, address string, data any) error {
	_, _, err := getMetadata(ctx, client, address, "", data)
	return err
}

func matchReleaseTarget(targets []warigari.ReleaseTarget, osName, arch string) (warigari.ReleaseTarget, bool) {
	for _, target := range targets {
		if target.GoOS == osName && target.GoArch == arch {
			return target, true
		}
	}
	return warigari.ReleaseTarget{}, false
}

func Check(ctx context.Context, installed, osName, arch, override string) (Status, error) {
	result := Status{Installed: installed, State: "unpublished", CheckedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	base, err := registry(override)
	if err != nil {
		return result, err
	}
	local := parseVersion(installed)
	if local == nil {
		return result, domain.Fail("SCHEMA_INVALID", "The installed build version is invalid.")
	}
	targets := warigari.ReleaseTargets()
	platform, supported := matchReleaseTarget(targets, osName, arch)
	if !supported {
		return result, domain.Fail("PLATFORM_UNSUPPORTED", "This OS and CPU have no Warigari release package.")
	}
	ctx, cancel := context.WithTimeout(ctx, metadataTimeout)
	defer cancel()
	client := newMetadataClient()
	var tags struct {
		Latest string `json:"latest"`
	}
	err = get(ctx, client, base+"/-/package/warigari/dist-tags", &tags)
	if errors.Is(err, missing) {
		return result, nil
	}
	if err != nil {
		return result, err
	}
	remote := parseVersion(tags.Latest)
	if remote == nil {
		return result, domain.Fail("SCHEMA_INVALID", "The registry did not provide a valid latest release version.")
	}
	result.Latest = &tags.Latest
	switch {
	case local[4] == "" && remote[4] != "":
		result.State = "prerelease-only"
		return result, nil
	case compare(remote, local) < 0:
		result.State = "ahead"
		return result, nil
	case compare(remote, local) == 0:
		result.State = "current"
		return result, nil
	}
	var release struct {
		Name    string            `json:"name"`
		Version string            `json:"version"`
		Schema  int               `json:"warigariSchemaVersion"`
		API     int               `json:"warigariApiVersion"`
		Targets map[string]string `json:"optionalDependencies"`
	}
	versionPath := url.PathEscape(tags.Latest)
	if err = get(ctx, client, base+"/warigari/"+versionPath, &release); err != nil {
		if errors.Is(err, missing) {
			err = domain.Fail("NETWORK_FAILED", "The latest launcher package is not available yet.")
		}
		return result, err
	}
	if release.Name != "warigari" || release.Version != tags.Latest || release.Schema != 1 || release.API != 1 {
		return result, domain.Fail("SCHEMA_UNSUPPORTED", "The latest launcher does not advertise compatible API and metadata versions. Review its release instructions.")
	}
	for _, target := range targets {
		if release.Targets["@warigari/cli-"+target.Platform()] != tags.Latest {
			return result, domain.Fail("SCHEMA_INVALID", "The release does not pin every platform package to the launcher version.")
		}
	}
	name := "@warigari/cli-" + platform.Platform()
	var target struct {
		Name    string   `json:"name"`
		Version string   `json:"version"`
		OS      []string `json:"os"`
		CPU     []string `json:"cpu"`
	}
	if err = get(ctx, client, base+"/"+url.PathEscape(name)+"/"+versionPath, &target); err != nil {
		if errors.Is(err, missing) {
			err = domain.Fail("DEPENDENCY_MISSING", "The matching platform package is not available yet.")
		}
		return result, err
	}
	if target.Name != name || target.Version != tags.Latest || len(target.OS) != 1 || target.OS[0] != platform.OS || len(target.CPU) != 1 || target.CPU[0] != platform.CPU {
		return result, domain.Fail("SCHEMA_INVALID", "The release platform package does not match this OS, CPU, and version.")
	}
	result.State = "available"
	return result, nil
}
