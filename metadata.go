// Package warigari exposes the versioned build and public contract metadata.
package warigari

import (
	"embed"
	"encoding/json"
	"io/fs"
)

//go:embed package.json contracts/commands.json contracts/errors.json contracts/schemas/*.json packages/targets.json
var metadata embed.FS

// Set by scripts/build.mjs for the binaries that go into release archives.
var releaseBinary string

func ReleaseBinary() bool { return releaseBinary == "true" }

func Version() string {
	var manifest struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(mustRead("package.json"), &manifest); err != nil || manifest.Version == "" {
		panic("invalid embedded package version")
	}
	return manifest.Version
}

// ReleaseTarget identifies a single build and distribution platform.
type ReleaseTarget struct {
	OS     string `json:"os"`
	CPU    string `json:"cpu"`
	GoOS   string `json:"goos"`
	GoArch string `json:"goarch"`
}

func (t ReleaseTarget) Platform() string { return t.OS + "-" + t.CPU }

func (t ReleaseTarget) ArchiveName(version string) string {
	return "warigari-" + version + "-" + t.Platform() + ".zip"
}

// ReleaseTargets uses the same manifest as the build and packaging scripts.
func ReleaseTargets() []ReleaseTarget {
	var targets []ReleaseTarget
	if err := json.Unmarshal(mustRead("packages/targets.json"), &targets); err != nil || len(targets) == 0 {
		panic("invalid embedded release targets")
	}
	return targets
}

func mustRead(name string) []byte {
	data, err := metadata.ReadFile(name)
	if err != nil {
		panic("missing embedded build metadata")
	}
	return data
}

func Contracts() map[string]any {
	var commands, errors any
	if json.Unmarshal(mustRead("contracts/commands.json"), &commands) != nil {
		panic("invalid command metadata")
	}
	if json.Unmarshal(mustRead("contracts/errors.json"), &errors) != nil {
		panic("invalid error metadata")
	}
	schemas := make(map[string]any)
	files, err := fs.Glob(metadata, "contracts/schemas/*.json")
	if err != nil {
		panic("invalid schema inventory")
	}
	for _, name := range files {
		var value map[string]any
		if json.Unmarshal(mustRead(name), &value) != nil {
			panic("invalid embedded schema")
		}
		schemas[value["$id"].(string)] = value
	}
	return map[string]any{"commands": commands, "errors": errors, "schemas": schemas}
}

func ErrorExitCode(code string) int {
	var catalog struct {
		Errors []struct {
			Code string `json:"code"`
			Exit int    `json:"exitCode"`
		} `json:"errors"`
	}
	if json.Unmarshal(mustRead("contracts/errors.json"), &catalog) != nil {
		return 1
	}
	for _, entry := range catalog.Errors {
		if entry.Code == code {
			return entry.Exit
		}
	}
	return 1
}
