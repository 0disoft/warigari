package storage

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"warigari/internal/adapters/discovery"
	"warigari/internal/domain"
)

func TestProjectReadinessExplainsPackageAndGoRequirements(t *testing.T) {
	s, root, workspace := registeredFixture(t)
	checkout := filepath.Join(root, "project")
	initRepository(t, checkout)
	files := map[string]string{
		"package.json": "{\"engines\":{\"node\":\">=24 <26\",\"npm\":\"^11 || ^12\"},\"packageManager\":\"bun@1.4.5\",\"scripts\":{\"prepare\":\"DO_NOT_EXECUTE\"}}",
		"go.mod":       "module example.invalid/project\ngo 1.24.0\ntoolchain go1.25.1\n",
	}
	for name, data := range files {
		if err := os.WriteFile(filepath.Join(checkout, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	scan, err := s.Scan(t.Context(), workspace, discovery.Options{})
	if err != nil {
		t.Fatal(err)
	}
	candidate := selected(t, scan, "project")
	if _, err = s.Execute(t.Context(), change("scan.register", workspace,
		map[string]any{"scanId": scan.ID, "candidateIds": []string{candidate.ID}})); err != nil {
		t.Fatal(err)
	}

	var probed []string
	report, err := s.WorkspaceReadinessWithVersions(t.Context(), workspace, []string{candidate.EntityID}, nil,
		map[string]string{"git": "available", "gh": "available", "ssh": "missing"}, func(tool string) (string, error) {
			if tool == "bun" {
				return "", os.ErrNotExist
			}
			return "tool", nil
		}, func(_ context.Context, _ string, tool string) ToolVersionReadiness {
			probed = append(probed, tool)
			return ToolVersionReadiness{State: "installed", Installed: map[string]string{"node": "26.0.0", "npm": "12.1.0", "go": "1.24.2"}[tool]}
		})
	if err != nil {
		t.Fatal(err)
	}
	sources := report.Projects[0].Environment.Sources
	if strings.Join(probed, ",") != "node,npm,go" || len(sources) != 2 || sources[0].Path != "package.json" || sources[1].Path != "go.mod" {
		t.Fatalf("sources %+v, probes %v", sources, probed)
	}
	want := []struct{ directive, state, action string }{
		{"engines", "mismatch", "use-compatible-version"},
		{"engines", "match", ""},
		{"packageManager", "missing", "install-tool"},
		{"go", "match", ""},
		{"toolchain", "mismatch", "review-toolchain"},
	}
	tools := append(sources[0].Tools, sources[1].Tools...)
	if len(tools) != len(want) {
		t.Fatalf("tools: %+v", tools)
	}
	for i, row := range want {
		if tool := tools[i]; tool.Directive != row.directive || tool.VersionCheck == nil || tool.VersionCheck.State != row.state || tool.Action != row.action {
			t.Fatalf("tool %d: %+v", i, tool)
		}
	}
	if err := s.Validator.CheckTyped("workspace-readiness", report, nil); err != nil {
		t.Fatal(err)
	}
	raw, _ := domain.Encode(report)
	if strings.Contains(string(raw), "DO_NOT_EXECUTE") {
		t.Fatal("the report exposed a lifecycle script")
	}
	for name, data := range files {
		got, err := os.ReadFile(filepath.Join(checkout, name))
		if err != nil || string(got) != data {
			t.Fatalf("%s changed during readiness: %v", name, err)
		}
	}
}

func TestEngineComparisonHandlesNumericBoundaries(t *testing.T) {
	for _, tc := range []struct {
		version, rangeText string
		match, understood  bool
	}{
		{"24.12.0", ">=24.9 <25", true, true},
		{"25.0.0", ">=24.9 <25", false, true},
		{"20.99.1", ">20", false, true},
		{"20.99.1", "<=20", true, true},
		{"0.4.9", "^0.4.3", true, true},
		{"0.5.0", "^0.4.3", false, true},
		{"1.3.0", "~1.2", false, true},
		{"18.0.0", "^18 || ^20", true, true},
		{"20.2.0", "^18 || ^20", true, true},
		{"19.0.0", "^18 || ^20", false, true},
		{"18.0.0", "^18 || ", false, false},
		{"18.0.0", "18.x", false, false},
	} {
		if match, understood := engineMatches(tc.version, tc.rangeText); match != tc.match || understood != tc.understood {
			t.Fatalf("%s against %s: got (%t, %t)", tc.version, tc.rangeText, match, understood)
		}
	}
}

func TestAlternativeRanges(t *testing.T) {
	if !compatibleRanges([]string{"^18 || ^22", ">=20 <23"}) || compatibleRanges([]string{"^18 || ^22", "^20"}) {
		t.Fatal("range intersection")
	}
}
