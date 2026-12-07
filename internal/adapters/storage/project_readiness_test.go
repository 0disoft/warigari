package storage

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"warigari/internal/adapters/discovery"
)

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
