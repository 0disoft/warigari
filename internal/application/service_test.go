package application

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"warigari"
)

func TestDoctorReportsMissingToolsWithoutWriting(t *testing.T) {
	root := t.TempDir()
	s := New()
	s.Lookup = func(name string) (string, error) { return "", errors.New("missing") }
	s.ConfigDir = func() (string, error) { return filepath.Join(root, "config"), nil }
	s.CacheDir = func() (string, error) { return filepath.Join(root, "cache"), nil }
	s.HomeDir = func() (string, error) { return root, nil }
	s.Env = func(name string) string {
		if name == "LOCALAPPDATA" || name == "XDG_DATA_HOME" {
			return filepath.Join(root, "data")
		}
		return ""
	}
	result := s.Execute(ID("req"), "doctor")
	if !result.OK || result.Data.(map[string]any)["ready"] != false {
		t.Fatal("doctor should return a successful diagnostic with missing dependencies")
	}
	entries, err := os.ReadDir(root)
	if err != nil || len(entries) != 0 {
		t.Fatal("diagnostics modified the filesystem")
	}
}

func TestStateStoreUsesResolvedPathWithoutDoctorChecks(t *testing.T) {
	root := t.TempDir()
	base := filepath.Join(root, "data")
	override := filepath.Join(root, "override")
	for _, tc := range []struct {
		name, platformPath, override, want string
	}{
		{"platform data", base, "", filepath.Join(base, "warigari")},
		{"explicit override", base, override, override},
		{"override without platform data", "", override, override},
		{"relative override", base, "relative", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := New()
			s.OS = "linux"
			s.HomeDir = func() (string, error) { return "", errors.New("unavailable") }
			s.Env = func(name string) string {
				switch name {
				case "XDG_DATA_HOME":
					return tc.platformPath
				case "WARIGARI_DATA_DIR":
					return tc.override
				}
				return ""
			}
			checks := 0
			s.Lookup = func(name string) (string, error) {
				checks++
				return filepath.Join(root, name), nil
			}
			store, err := s.stateStore()
			if checks != 0 {
				t.Fatal("initializing the store ran diagnostic tool checks")
			}
			if tc.want == "" {
				if err == nil {
					t.Fatal("relative data override was accepted")
				}
			} else if err != nil || store.Directory != tc.want {
				t.Fatalf("expected store at %q, got %v (%v)", tc.want, store, err)
			}
			if got := s.Doctor()["directories"].(map[string]string)["data"]; got != tc.want {
				t.Fatalf("doctor reported %q, want %q", got, tc.want)
			}
		})
	}
}

func TestMetadataAndUnavailableCommands(t *testing.T) {
	s := New()
	version := s.Execute(ID("req"), "version")
	if version.Data.(map[string]any)["version"] != warigari.Version() {
		t.Fatal("version drift")
	}
	if len(warigari.Contracts()["schemas"].(map[string]any)) < 9 {
		t.Fatal("schema inventory is incomplete")
	}
	if s.Execute(ID("req"), "upgrade").ExitCode() != 5 {
		t.Fatal("a CLI-only upgrade must not execute through application dispatch")
	}
	if s.Execute(ID("req"), "shell.exec").ExitCode() != 2 {
		t.Fatal("unknown commands must be rejected")
	}
	data, err := json.Marshal(s.Execute(ID("req"), "schema"))
	if err != nil || len(data) == 0 {
		t.Fatal("schema result is not serializable")
	}
}
