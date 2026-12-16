package gitremote

import "testing"

func TestPrivateHost(t *testing.T) {
	if !PrivateHTTPS("git.example.org", "https://git.example.org/team/sub/project.git") {
		t.Fatal("nested")
	}
	for _, v := range []string{"https://a@git.example.org/t/p", "https://git.example.org.evil/t/p", "https://git.example.org/t/%2e%2e", "https://git.example.org/t/p?token=x", "file:///tmp/repo", "https://git.example.org/t/../x"} {
		if PrivateHTTPS("git.example.org", v) {
			t.Fatal(v)
		}
	}
}
