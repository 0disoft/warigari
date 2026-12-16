package storage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"warigari/internal/adapters/discovery"
	"warigari/internal/domain"
)

func assertProjectToolVersions(t *testing.T, s *Store, dir, workspace, repository string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, ".tool-versions"), []byte("nodejs 24\nnode 22.1.0\npython 3.13\ngo latest\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var calls []string
	probe := func(_ context.Context, _, command string) ToolVersionReadiness {
		calls = append(calls, command)
		if command == "node" {
			return ToolVersionReadiness{State: "installed", Installed: "24.1.0"}
		}
		return ToolVersionReadiness{State: "missing"}
	}
	result, err := s.WorkspaceReadinessWithVersions(t.Context(), workspace, []string{repository}, nil,
		map[string]string{"git": "available"}, func(string) (string, error) { return "", os.ErrNotExist }, probe)
	if err != nil || len(result.Projects) != 1 || result.Projects[0].Environment == nil {
		t.Fatalf("readiness: %+v, %v", result, err)
	}
	got := result.Projects[0].Environment.Sources[0].Tools
	want := []ToolVersionReadiness{{State: "match", Installed: "24.1.0"}, {State: "mismatch", Installed: "24.1.0"}, {State: "missing"}, {State: "review"}}
	if len(got) != len(want) || !slices.Equal(calls, []string{"node", "python"}) {
		t.Fatalf("comparisons: %+v, calls: %v", got, calls)
	}
	for i, tool := range got {
		if tool.VersionCheck == nil || *tool.VersionCheck != want[i] {
			t.Fatalf("%s: got %+v, want %+v", tool.Name, tool.VersionCheck, want[i])
		}
	}
}

func TestProjectReadinessComparesVersionsAfterClone(t *testing.T) {
	s, root, workspace, repositories := cloneParentFixture(t, syncRemotes(t))
	ids := repositories[:1]
	plan, err := s.GitPrepare(t.Context(), change("repo.clone", workspace, map[string]any{"repositoryIds": ids}), true)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(root, filepath.FromSlash(plan.Targets[0].Path))
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("clone path must start empty: %v", err)
	}
	result, err := s.GitApply(t.Context(), plan, domain.ID("req"), domain.Hash("tool check clone"))
	if err != nil || len(result.Items) != 1 || result.Items[0].State != "succeeded" {
		t.Fatalf("clone: %+v, %v", result, err)
	}
	assertProjectToolVersions(t, s, dir, workspace, ids[0])
}

func TestProjectReadinessReadsStaticDeclarationsOnlyForVerifiedCheckout(t *testing.T) {
	ctx := t.Context()
	s, workspace, workspaceID := registeredFixture(t)
	dir := filepath.Join(workspace, "verified")
	initRepository(t, dir)
	write := func(name, content string) {
		t.Helper()
		filename := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(filename), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filename, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(".tool-versions", "nodejs 22.15.0 24 # comment\r\ncustom 2.1\npython ref:private-branch\n")
	write("mise.toml", `
[tools]
go = { version = "1.27", other = "do not expose" }
node = ["22", { version = "24" }]
python = "3.13"
dynamic = "{{env.TEST_SECRET}}"
"npm:@scope/project" = "2"

[env]
TEST_SECRET = "do not expose"

[tasks.setup]
run = "never-run-this"
`)
	write(".devcontainer/devcontainer.json", "this does not have to parse")
	report, err := s.Scan(ctx, workspaceID, discovery.Options{})
	if err != nil {
		t.Fatal(err)
	}
	candidate := selected(t, report, "verified")
	if _, err := s.Execute(ctx, change("scan.register", workspaceID, map[string]any{
		"scanId": report.ID, "candidateIds": []string{candidate.ID},
	})); err != nil {
		t.Fatal(err)
	}

	tools := map[string]string{"git": "available"}
	ids := []string{candidate.EntityID}
	plain, err := s.WorkspaceReadiness(ctx, workspaceID, ids, nil, tools, nil)
	if err != nil || len(plain.Projects) != 1 || plain.Projects[0].State != "ready" || plain.Projects[0].Environment != nil {
		t.Fatalf("default report changed: %+v, %v", plain, err)
	}
	var lookedUp []string
	lookup := func(name string) (string, error) {
		lookedUp = append(lookedUp, name)
		if name == "python" {
			return "", errors.New("missing")
		}
		return "private path", nil
	}
	detailed, err := s.WorkspaceReadiness(ctx, workspaceID, ids, nil, tools, lookup)
	want := &ProjectEnvironment{State: "inspected", Sources: []ProjectToolSource{
		{Path: ".tool-versions", State: "review", Tools: []ProjectTool{
			{Name: "nodejs", Versions: []string{"22.15.0", "24"}, Command: "found"},
			{Name: "custom", Versions: []string{"2.1"}, Command: "unverified"},
		}},
		{Path: "mise.toml", State: "review", Tools: []ProjectTool{
			{Name: "go", Versions: []string{"1.27"}, Command: "found"},
			{Name: "node", Versions: []string{"22", "24"}, Command: "found"},
			{Name: "python", Versions: []string{"3.13"}, Command: "missing"},
		}},
		{Path: ".devcontainer/devcontainer.json", State: "present", Tools: []ProjectTool{}},
	}}
	if err != nil || len(detailed.Projects) != 1 {
		t.Fatalf("could not inspect the checkout: %+v, %v", detailed, err)
	}
	if got := detailed.Projects[0].Environment; !reflect.DeepEqual(got, want) {
		t.Fatalf("unexpected static report: got %+v, want %+v", got, want)
	}
	if !slices.Equal(lookedUp, []string{"node", "go", "python"}) {
		t.Fatalf("unexpected PATH lookups: %v", lookedUp)
	}
	write("mise.toml", "[tools]\n")
	assertProjectToolVersions(t, s, dir, workspaceID, candidate.EntityID)

	// Re-create a Git checkout in the same path while retaining the old
	// directory, so the filesystem cannot reuse its native identity.
	if err := os.Rename(dir, filepath.Join(workspace, "old-checkout")); err != nil {
		t.Fatal(err)
	}
	initRepository(t, dir)
	write(".tool-versions", "bun 1.0")
	lookedUp = nil
	replaced, err := s.WorkspaceReadiness(ctx, workspaceID, ids, nil, tools, lookup)
	if err != nil || len(replaced.Projects) != 1 || replaced.Projects[0].State != "checkout-review" ||
		replaced.Projects[0].Environment != nil || len(lookedUp) != 0 {
		t.Fatalf("unverified checkout was inspected: %+v, %v", replaced, err)
	}
}

func TestProjectReadinessDeclinesOversizedAndLinkedConfigs(t *testing.T) {
	ctx := t.Context()
	s, workspace, workspaceID := registeredFixture(t)
	dir := filepath.Join(workspace, "project")
	initRepository(t, dir)
	report, err := s.Scan(ctx, workspaceID, discovery.Options{})
	if err != nil {
		t.Fatal(err)
	}
	candidate := selected(t, report, "project")
	if _, err := s.Execute(ctx, change("scan.register", workspaceID, map[string]any{
		"scanId": report.ID, "candidateIds": []string{candidate.ID},
	})); err != nil {
		t.Fatal(err)
	}
	tooBig := strings.Repeat("# comment\n", projectConfigLimit/10+1)
	if err := os.WriteFile(filepath.Join(dir, ".tool-versions"), []byte(tooBig), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "mise.toml"), []byte("[tools\nnode = '24'"), 0600); err != nil {
		t.Fatal(err)
	}
	var want = []ProjectToolSource{
		{Path: ".tool-versions", State: "unavailable", Tools: []ProjectTool{}},
		{Path: "mise.toml", State: "review", Tools: []ProjectTool{}},
	}
	outside := t.TempDir()
	if err := os.WriteFile(filepath.Join(outside, "devcontainer.json"), []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(dir, ".devcontainer")); err == nil {
		want = append(want, ProjectToolSource{Path: ".devcontainer/devcontainer.json", State: "unavailable", Tools: []ProjectTool{}})
	} else {
		t.Logf("directory symlinks unavailable on this host: %v", err)
	}
	lookup := func(name string) (string, error) {
		t.Errorf("invalid metadata requested a PATH lookup for %q", name)
		return "", errors.New("missing")
	}
	reportWithTools, err := s.WorkspaceReadiness(ctx, workspaceID, []string{candidate.EntityID}, nil,
		map[string]string{"git": "available"}, lookup)
	if err != nil || len(reportWithTools.Projects) != 1 || reportWithTools.Projects[0].Environment == nil {
		t.Fatalf("unexpected readiness report: %+v, %v", reportWithTools, err)
	}
	if got := reportWithTools.Projects[0].Environment.Sources; !reflect.DeepEqual(got, want) {
		t.Fatalf("unexpected source states: got %+v, want %+v", got, want)
	}
}

func TestContainerKind(t *testing.T) {
	for raw, want := range map[string]string{`{"image":"private","postCreateCommand":"secret"}`: "image", `{"build":{}}`: "build", `{"dockerComposeFile":["file"]}`: "dockerComposeFile", `{"image":"a","build":{}}`: "", `{"image":null}`: ""} {
		if containerKind([]byte(raw)) != want {
			t.Fatal(raw)
		}
	}
}
