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

func TestProjectRuntimeGroups(t *testing.T) {
	row := func(id, version string) ProjectReadiness {
		return ProjectReadiness{ID: id, Environment: &ProjectEnvironment{State: "inspected", Sources: []ProjectToolSource{{State: "declared", Tools: []ProjectTool{{Name: "node", Versions: []string{version}, Command: "missing"}}}}}}
	}
	rows := []ProjectReadiness{row("legacy", "18.20.0"), row("web", "22.14.0"), row("dashboard", "22"), row("api", "22.14.0")}
	r := EnvironmentReport{Readiness: Readiness{Projects: rows}, Groups: RuntimeGroups(rows), Manager: "mise"}
	tools := environmentFixtureTools()
	tools.Managed = func(_ context.Context, _, _, _, v string) string {
		if v == "22.14.0" {
			return "/managed/bin/node"
		}
		return ""
	}
	if err := r.planTools(t.Context(), "", nil, tools); err != nil {
		t.Fatal(err)
	}
	if len(r.Actions) != 2 || r.Actions[0].State != "install" || r.Actions[1].State != "managed" || len(r.Groups[1].Projects) != 3 {
		t.Fatalf("%+v", r)
	}
	for i, p := range rows {
		if r.toolsReady(p) != (i != 0) {
			t.Fatalf("wrong project readiness %s", p.ID)
		}
	}
}

func TestRuntimeInventory(t *testing.T) {
	s, dir, _, _, _ := handoffFixture(t)
	for _, version := range []string{"18.20.0", "22.14.0"} {
		path := filepath.Join(s.Directory, "runtimes", "installs", "node", version)
		if err := os.MkdirAll(path, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(path, "node"), []byte("abc"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(dir, ".node-version"), []byte("22"), 0600); err != nil {
		t.Fatal(err)
	}
	r, err := s.RuntimeInventory(t.Context(), environmentFixtureTools())
	if err != nil || !r.Complete || r.UnusedBytes != 3 || len(r.Entries) != 2 || r.Entries[0].State != "unused" || r.Entries[1].State != "referenced" {
		t.Fatalf("%+v %v", r, err)
	}
	if err := os.WriteFile(filepath.Join(dir, environmentFile), []byte("{}"), 0600); err != nil {
		t.Fatal(err)
	}
	r, err = s.RuntimeInventory(t.Context(), environmentFixtureTools())
	if err != nil || r.Complete || r.UnusedBytes != 0 || r.Entries[0].State != "unknown" {
		t.Fatalf("%+v %v", r, err)
	}
}
