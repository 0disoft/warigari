package gitremote

import (
	"strings"
	"testing"
)

func TestGitLabRemote(t *testing.T) {
	for _, remote := range []string{
		"https://gitlab.com/Org/Tools/Project.git",
		"git@gitlab.com:org/tools/project.git",
		"ssh://git@gitlab.com:22/org/tools/project",
	} {
		if got := GitLabIdentity(remote); got != "org/tools/project" {
			t.Errorf("%q identity = %q", remote, got)
		}
	}
	for _, remote := range []string{
		"https://gitlab.example/org/project", "https://gitlab.com:5443/org/project",
		"https://gitlab.com/org/../project", "https://gitlab.com/org%2fproject",
		"ssh://another@gitlab.com/org/project", "https://user:private@gitlab.com/org/project",
		"https://gitlab.com/org/project?access_token=fixture", "https://gitlab.com/org/project/",
	} {
		if got := GitLabIdentity(remote); got != "" {
			t.Errorf("unexpected recognized identity %q", got)
		}
	}
	if got := CloneURL(nil, "org/tools/project", "ssh"); got != "git@gitlab.com:org/tools/project.git" {
		t.Fatal(got)
	}
	if got := CloneURL(nil, "org/tools/project", "https"); got != "https://gitlab.com/org/tools/project.git" {
		t.Fatal(got)
	}
}

func TestGitLabInputPathBoundaries(t *testing.T) {
	maxPath := strings.Repeat(strings.Repeat("a", 204)+"/", 4) + strings.Repeat("b", 204)
	for _, path := range []string{"Org/Sub_Group/Tool-1.0", strings.Repeat("a/", 20) + "tool", maxPath} {
		if !GitLabProject(path) {
			t.Errorf("rejected input %q", path)
		}
	}
	for _, path := range []string{"org/Tool.GIT", "org/Kit", "org/a..b/tool", "org/sub./tool", "org//tool", strings.Repeat("a/", 21) + "tool", maxPath + "b"} {
		if GitLabProject(path) {
			t.Errorf("accepted input %q", path)
		}
	}
}
