package storage

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestRuntimeFilesAndConflicts(t *testing.T) {
	s, root, workspace, id := gitWorkspace(t)
	for name, content := range map[string]string{
		".nvmrc": "v22.3.1", ".node-version": "20", "pyproject.toml": "[project]\nrequires-python = '>=3.11, <3.13'", ".python-version": "3.12.1",
		"rust-toolchain.toml": "[toolchain]\nchannel='1.80.0'", ".java-version": "21", "pnpm-lock.yaml": "lockfileVersion: 9",
	} {
		if err := os.WriteFile(filepath.Join(root, "project", name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	report, err := s.WorkspaceReadinessWithVersions(t.Context(), workspace, []string{id}, nil, map[string]string{"git": "available", "gh": "available", "ssh": "available"}, func(name string) (string, error) { return name, nil }, func(context.Context, string, string) ToolVersionReadiness {
		return ToolVersionReadiness{State: "installed", Installed: "3.12.1"}
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Validator.CheckTyped("workspace-readiness", report, nil); err != nil {
		t.Fatal(err)
	}
	groups := RuntimeGroups(report.Projects)
	if len(groups) != 5 || groups[1].Tool != "node" || groups[1].State != "conflict" || groups[3].Tool != "python" || groups[3].State != "compatible" {
		t.Fatalf("%+v", groups)
	}
	if pythonRange("!=3.10") != "" || pythonRange(">3.10") != ">3.10.0" {
		t.Fatal("unsafe Python comparison")
	}
	for _, item := range []struct {
		a, b       string
		compatible bool
	}{{"^0.2.1", "0.3", false}, {">22", "22.2", false}, {">=20 <23", "22", true}, {"~1.2.3", "1.3", false}} {
		if compatibleRanges([]string{item.a, item.b}) != item.compatible {
			t.Fatalf("range: %+v", item)
		}
	}
}
