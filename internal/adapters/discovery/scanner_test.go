package discovery

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"warigari/internal/domain"
)

func git(t *testing.T, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(entry), "GIT_") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture Git failed: %v: %s", err, output)
	}
}
func directory(t *testing.T, root, name string) string {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(p, 0700); err != nil {
		t.Fatal(err)
	}
	return p
}
func text(t *testing.T, root, name, value string) {
	t.Helper()
	p := filepath.Join(root, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(value), 0600); err != nil {
		t.Fatal(err)
	}
}
func scan(t *testing.T, root string, options Options) Report {
	t.Helper()
	r, err := Scan(context.Background(), root, domain.Workspace{ID: domain.ID("ws"), Scan: domain.Scan{Disabled: []string{}, Patterns: []string{}}}, domain.LocalWorkspace{Bindings: []domain.Binding{}}, options, DefaultLimits)
	if err != nil {
		t.Fatal(err)
	}
	return r
}
func candidates(r Report) map[string]Candidate {
	result := map[string]Candidate{}
	for _, c := range r.Candidates {
		result[c.Path] = c
	}
	return result
}

func TestGitBoundariesClassificationsAndSecretRedaction(t *testing.T) {
	root := t.TempDir()
	repo := directory(t, root, "personal/project")
	git(t, "init", "--template=", "--initial-branch=main", repo)
	git(t, "-C", repo, "remote", "add", "origin", "https://test-user:never-print-this-secret@github.com/example/project.git")
	directory(t, repo, "src/not-a-category")
	directory(t, root, "empty")
	directory(t, root, ".hidden")
	local := directory(t, root, "local")
	git(t, "init", "--template=", "--initial-branch=main", local)
	other := directory(t, root, "other")
	git(t, "init", "--template=", "--initial-branch=main", other)
	git(t, "-C", other, "remote", "add", "origin", "https://other.invalid/org/repo.git")
	bare := directory(t, root, "bare")
	git(t, "init", "--bare", "--template=", bare)
	text(t, root, "linked/.git", "gitdir: /not-followed/repo/.git/worktrees/linked\n")
	text(t, root, "module/.git", "gitdir: ../parent/.git/modules/module\n")
	text(t, root, "broken/.git", "not Git metadata")
	text(t, root, "separate/.git", "gitdir: /external/not-followed/admin\n")
	ambiguous := directory(t, root, "ambiguous")
	git(t, "init", "--template=", "--initial-branch=main", ambiguous)
	git(t, "-C", ambiguous, "remote", "add", "origin", "https://github.com/example/first.git")
	git(t, "-C", ambiguous, "remote", "add", "upstream", "https://github.com/example/second.git")
	included := directory(t, root, "included")
	git(t, "init", "--template=", "--initial-branch=main", included)
	git(t, "-C", included, "config", "include.path", "/external/not-read/config")
	directory(t, root, "node_modules/hidden")
	text(t, root, ".gitignore", "empty/\n")
	report := scan(t, root, Options{})
	found := candidates(report)
	for _, name := range []string{"personal", "personal/project", "empty", ".hidden", "local", "other", "bare", "linked", "module", "broken"} {
		if _, ok := found[name]; !ok {
			t.Fatalf("missing %s", name)
		}
	}
	if _, ok := found["personal/project/src"]; ok {
		t.Fatal("entered Git working tree")
	}
	if _, ok := found["node_modules"]; ok {
		t.Fatal("default exclusion ignored")
	}
	if found["personal/project"].GitHub == nil || found["personal/project"].GitHub.Owner != "example" {
		t.Fatal("GitHub identity missing")
	}
	for name, structure := range map[string]string{"local": "local-only", "other": "unsupported-remote", "bare": "bare", "linked": "linked-worktree", "module": "submodule", "broken": "invalid-git", "separate": "separate-git-dir", "ambiguous": "ambiguous-remotes", "included": "special-config"} {
		if found[name].Structure != structure {
			t.Fatalf("%s: %+v", name, found[name])
		}
	}
	if found["bare"].Registerable || found["linked"].Registerable || found["module"].Registerable {
		t.Fatal("special structure can be auto-registered")
	}
	raw, _ := json.Marshal(report)
	if strings.Contains(string(raw), "never-print-this-secret") || strings.Contains(string(raw), "test-user") {
		t.Fatal("remote credentials escaped into output")
	}
	rootFS, _ := os.OpenRoot(repo)
	defer rootFS.Close()
	_, err := Scan(context.Background(), repo, domain.Workspace{}, domain.LocalWorkspace{}, Options{}, DefaultLimits)
	fault, ok := err.(*domain.Fault)
	if !ok || fault.Code != "SCAN_ROOT_IS_REPOSITORY" {
		t.Fatal("repository root was accepted", err)
	}
}

func TestIgnoreRulesMatchGitForDirectoryPaths(t *testing.T) {
	patterns := []string{"# comment", "/root-only/", "**/cache/", "**/generated-*/", "!**/generated-src/", "**/lib/pkg/", "a/**/z/", "build/", "!build/", "literal\\ space/", `\#name/`, `\!name/`, `trailing\ /`, "class[0-9]/", "not[!ab]/", "digit[[:digit:]]/", "[[]literal/", "parent/**", "!parent/keep/", `tmp[\]a]/`, `not-close[!\]]/`, `repo[\d]/`, `lib[\q]/`, `app[!\n]/`, `mark[a\-z]/`}
	root := t.TempDir()
	git(t, "init", "--template=", "--initial-branch=main", root)
	text(t, root, ".gitignore", strings.Join(patterns, "\n")+"\n")
	policy := Policy{Patterns: patterns}
	rules := compileRules(policy)
	for _, p := range []string{"root-only", "other/root-only", "cache", "x/cache", "a/b/c/generated-out", "generated-src", "a/b/generated-src", "a/b/lib/pkg", "a/b/pkg", "a/z", "a/b/z", "a/b/c/z", "build", "literal space", "#name", "!name", "class2", "classx", "notc", "nota", "digit2", "[literal", "parent", "parent/skip", "parent/keep", "tmp]", "tmpa", "tmpb", "not-close]", "not-closea", "repod", "repo1", "libq", "appn", "appx", "mark-", "markb"} {
		directory(t, root, p)
		cmd := exec.Command("git", "-C", root, "check-ignore", "--no-index", "--", p)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
		err := cmd.Run()
		want := err == nil
		if got := excluded(policy, rules, p); got != want {
			t.Errorf("%q: scanner %v, Git %v", p, got, want)
		}
	}
	if runtime.GOOS != "windows" {
		directory(t, root, "trailing ")
		if !excluded(policy, rules, "trailing ") {
			t.Fatal("escaped trailing space ignored")
		}
	}
}

func TestExclusionsLimitsInvalidNamesAndCancellation(t *testing.T) {
	root := t.TempDir()
	directory(t, root, "node_modules/kept")
	directory(t, root, "ignored/deep")
	directory(t, root, "visible/skip")
	directory(t, root, "also-visible")
	text(t, root, ".warigariignore", "ignored/\n!ignored/deep/\nvisible/*\n")
	report := scan(t, root, Options{IncludeDefaults: []string{"node_modules"}})
	found := candidates(report)
	if _, ok := found["node_modules/kept"]; !ok {
		t.Fatal("explicit default override failed")
	}
	if _, ok := found["ignored/deep"]; ok {
		t.Fatal("negation traversed excluded parent")
	}
	if _, ok := found["visible/skip"]; ok {
		t.Fatal("root ignore rule failed")
	}
	if runtime.GOOS != "windows" {
		directory(t, root, "NUL")
		directory(t, root, "Café")
		directory(t, root, "Cafe\u0301")
		directory(t, root, "Case")
		directory(t, root, "case")
		_ = os.Symlink(t.TempDir(), filepath.Join(root, "linked"))
		report = scan(t, root, Options{})
		found = candidates(report)
		if found["NUL"].Registerable || found["Cafe\u0301"].Registerable {
			t.Fatal("non-portable name can register")
		}
		if runtime.GOOS == "linux" && found["Case"].Registerable {
			t.Fatal("case collision can register")
		}
		if _, ok := found["linked"]; ok {
			t.Fatal("followed symlink")
		}
	}
	tiny := DefaultLimits
	tiny.Candidates = 1
	r, err := Scan(context.Background(), root, domain.Workspace{}, domain.LocalWorkspace{}, Options{}, tiny)
	if err != nil || r.Complete || len(r.Candidates) > 1 {
		t.Fatal("candidate bound failed", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = Scan(ctx, root, domain.Workspace{}, domain.LocalWorkspace{}, Options{}, DefaultLimits)
	if fault, ok := err.(*domain.Fault); !ok || fault.Code != "CANCELLED" {
		t.Fatal("cancellation ignored", err)
	}
	if runtime.GOOS != "windows" && os.Geteuid() != 0 {
		locked := directory(t, root, "denied")
		_ = os.Chmod(locked, 0000)
		defer os.Chmod(locked, 0700)
		r = scan(t, root, Options{})
		if r.Complete {
			t.Fatal("permission error hidden")
		}
	}
}

func TestScanEntryLimitDistinguishesExhaustionFromTruncation(t *testing.T) {
	root := t.TempDir()
	child := directory(t, root, "child")
	if err := os.WriteFile(filepath.Join(root, "file"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	limits := DefaultLimits
	limits.Entries = 2
	check := func(complete bool) {
		t.Helper()
		report, err := Scan(context.Background(), root, domain.Workspace{}, domain.LocalWorkspace{}, Options{}, limits)
		if err != nil || report.Complete != complete || report.Visited != limits.Entries {
			t.Fatalf("wanted complete=%t at %d entries, got complete=%t visited=%d diagnostics=%+v err=%v", complete, limits.Entries, report.Complete, report.Visited, report.Diagnostics, err)
		}
	}
	check(true)
	if err := os.WriteFile(filepath.Join(child, "nested"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	check(false)
	if err := os.WriteFile(filepath.Join(root, "extra"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	check(false)
}

func TestGitHubIdentityParsing(t *testing.T) {
	for _, remote := range []string{"git@github.com:owner/repo.git", "ssh://git@github.com/owner/repo.git", "https://github.com/owner/repo"} {
		if GitHubIdentity(remote) == nil {
			t.Fatal("valid identity rejected")
		}
	}
	for _, remote := range []string{"https://github.com.attacker.invalid/o/r", "file:///tmp/repo", "https://github.com/o/r?token=secret", "ssh://git@github.com:444/o/r", "https://github.com/o/../r", "git@alias:o/r"} {
		if GitHubIdentity(remote) != nil {
			t.Fatal("unsupported identity accepted")
		}
	}
}

func TestReincludedParentDoesNotOverrideChildExclusions(t *testing.T) {
	for _, allow := range []string{"!keep/", "!/keep/"} {
		t.Run(allow, func(t *testing.T) {
			root := t.TempDir()
			text(t, root, ".warigariignore", "keep/\nsecret/\n"+allow+"\n")
			for _, name := range []string{"keep/secret", "keep/visible", "keep/node_modules"} {
				git(t, "init", "--template=", "--initial-branch=main", directory(t, root, name))
			}
			found := candidates(scan(t, root, Options{}))
			if _, ok := found["keep/visible"]; !ok {
				t.Fatal("the explicitly reopened directory should be traversed")
			}
			for _, name := range []string{"keep/secret", "keep/node_modules"} {
				if _, ok := found[name]; ok {
					t.Errorf("scan returned excluded repository %s", name)
				}
			}
			fs, err := os.OpenRoot(root)
			if err != nil {
				t.Fatal(err)
			}
			defer fs.Close()
			preferred := []string{"keep/secret", "keep/visible", "keep/node_modules"}
			got, _, err := PreferredRestoreCheckouts(t.Context(), fs, domain.Workspace{}, domain.LocalWorkspace{}, preferred, nil)
			if err != nil || len(got) != 1 || got[0].Path != "keep/visible" {
				t.Fatalf("expected only the visible restore candidate, got %d, err=%v", len(got), err)
			}
		})
	}
}

func TestScanUsesLastCoreBareSetting(t *testing.T) {
	root := t.TempDir()
	for name, values := range map[string]string{
		"bare-last":     "bare = false\n bare = true",
		"worktree-last": "bare = true\n bare = false",
	} {
		dir := directory(t, root, name)
		git(t, "init", "--template=", "--initial-branch=main", dir)
		text(t, dir, ".git/config", "[core]\n "+values+"\n")
	}
	found := candidates(scan(t, root, Options{}))
	if c := found["bare-last"]; c.Registerable || c.Structure != "special-config" {
		t.Errorf("effective core.bare=true must block registration: %+v", c)
	}
	if c := found["worktree-last"]; !c.Registerable || c.Structure != "local-only" {
		t.Errorf("effective core.bare=false must allow an ordinary checkout: %+v", c)
	}
}

func TestScanIgnoresLeadingUTF8BOMButHashesOriginalFile(t *testing.T) {
	root := t.TempDir()
	directory(t, root, "ignored/child")
	directory(t, root, "visible")
	raw := "\ufeffignored/\r\n# comment\r\n"
	text(t, root, ".warigariignore", raw)
	report := scan(t, root, Options{})
	if report.Policy.IgnoreDigest != domain.Digest([]byte(raw)) {
		t.Fatal("ignore evidence must cover the original bytes")
	}
	found := candidates(report)
	if len(found) != 1 || found["visible"].Path != "visible" {
		t.Fatalf("expected only visible after the first exclusion, got %d candidates", len(found))
	}
	for _, d := range report.Diagnostics {
		if d.Path == "ignored" && d.Code == "SCAN_EXCLUDED" {
			return
		}
	}
	t.Fatal("missing exclusion diagnostic for the first pattern")
}

func TestScanCoreBareBooleanForms(t *testing.T) {
	root := t.TempDir()
	for name, value := range map[string]string{
		"mixed-case": "FaLsE", "disabled": "off", "negative": "NO", "zero": "0", "empty": "",
		"enabled": "yes", "invalid-first": "bad\n bare = false",
	} {
		dir := directory(t, root, name)
		git(t, "init", "--template=", "--initial-branch=main", dir)
		text(t, dir, ".git/config", "[core]\n bare = "+value+"\n")
	}
	found := candidates(scan(t, root, Options{}))
	for _, name := range []string{"mixed-case", "disabled", "negative", "zero", "empty"} {
		if c := found[name]; !c.Registerable || c.Structure != "local-only" {
			t.Errorf("%s should be a normal checkout, got %q", name, c.Structure)
		}
	}
	for _, name := range []string{"enabled", "invalid-first"} {
		if c := found[name]; c.Kind != "repository" || c.Registerable || len(c.Diagnostics) == 0 {
			t.Errorf("%s must be visible and blocked, got %q", name, c.Structure)
		}
	}
}
