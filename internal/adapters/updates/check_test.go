package updates

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"warigari/internal/domain"
)

func TestReleaseMetadataMustBeCompleteCompatibleAndNewer(t *testing.T) {
	for _, tc := range []struct {
		name, installed, latest, state, code string
		schema                               int
		missingTarget                        bool
	}{
		{name: "absent", installed: "0.1.0", state: "unpublished"},
		{name: "stable skips prereleases", installed: "0.1.0", latest: "0.2.0-rc.1", state: "prerelease-only"},
		{name: "identical", installed: "0.1.0", latest: "0.1.0", state: "current"},
		{name: "downgrade", installed: "0.1.1", latest: "0.1.0", state: "ahead"},
		{name: "new prerelease", installed: "0.1.0-dev.2", latest: "0.1.0-dev.10", schema: 1, state: "available"},
		{name: "unknown metadata version", installed: "0.1.0", latest: "0.2.0", schema: 2, code: "SCHEMA_UNSUPPORTED"},
		{name: "unfinished publication", installed: "0.1.0", latest: "0.2.0", schema: 1, missingTarget: true, code: "DEPENDENCY_MISSING"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var value any
				switch r.URL.Path {
				case "/-/package/warigari/dist-tags":
					if tc.latest == "" {
						w.WriteHeader(404)
						return
					}
					value = map[string]string{"latest": tc.latest}
				case "/warigari/" + tc.latest:
					targets := map[string]string{}
					for _, osName := range []string{"linux", "darwin", "win32"} {
						for _, cpu := range []string{"x64", "arm64"} {
							targets["@warigari/cli-"+osName+"-"+cpu] = tc.latest
						}
					}
					value = map[string]any{"name": "warigari", "version": tc.latest, "warigariApiVersion": 1, "warigariSchemaVersion": tc.schema, "optionalDependencies": targets}
				case "/@warigari/cli-linux-x64/" + tc.latest:
					if tc.missingTarget {
						w.WriteHeader(404)
						return
					}
					value = map[string]any{"name": "@warigari/cli-linux-x64", "version": tc.latest, "os": []string{"linux"}, "cpu": []string{"x64"}}
				default:
					t.Errorf("Unexpected update request path: %q", r.URL.Path)
					w.WriteHeader(404)
					return
				}
				_ = json.NewEncoder(w).Encode(value)
			}))
			defer server.Close()
			status, err := Check(context.Background(), tc.installed, "linux", "amd64", server.URL)
			if tc.code != "" {
				var fault *domain.Fault
				if !errors.As(err, &fault) || fault.Code != tc.code {
					t.Fatal(err)
				}
			} else if err != nil || status.State != tc.state {
				t.Fatal(status, err)
			}
		})
	}
}

func TestInterruptedReleaseTransfersKeepTheirFailureCode(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", "128")
		_, _ = w.Write([]byte("{"))
	}))
	defer server.Close()
	update := ArchiveUpdate{size: 128}
	for _, tc := range []struct {
		name string
		run  func(context.Context) error
	}{
		{"registry", func(ctx context.Context) error {
			_, err := Check(ctx, "0.2.0", "linux", "amd64", server.URL)
			return err
		}},
		{"release list", func(ctx context.Context) error {
			_, _, err := checkArchive(ctx, server.URL, "0.2.0", "linux", "amd64")
			return err
		}},
		{"archive", func(ctx context.Context) error {
			_, err := update.stage(ctx, server.Client(), server.URL, filepath.Join(t.TempDir(), "warigari"), "linux")
			return err
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			check := func(ctx context.Context, code string) {
				t.Helper()
				err := tc.run(ctx)
				var f *domain.Fault
				if !errors.As(err, &f) || f.Code != code {
					t.Fatalf("wanted %s, got %v", code, err)
				}
			}
			check(t.Context(), "NETWORK_FAILED")
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			check(ctx, "CANCELLED")
		})
	}
}
