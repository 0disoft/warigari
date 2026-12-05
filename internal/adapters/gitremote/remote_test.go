package gitremote

import "testing"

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
