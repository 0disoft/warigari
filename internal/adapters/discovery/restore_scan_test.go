package discovery

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"warigari/internal/domain"
)

func requireRestoreGit(t testing.TB) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Fatal(err)
	}
}

func restoreCheckout(t testing.TB, root, relative, project string) string {
	t.Helper()
	directory := filepath.Join(root, filepath.FromSlash(relative), ".git")
	for _, name := range []string{"objects", "refs"} {
		if err := os.MkdirAll(filepath.Join(directory, name), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(directory, "HEAD"), []byte("ref: refs/heads/main\n"), 0600); err != nil {
		t.Fatal(err)
	}
	config := filepath.Join(directory, "config")
	if err := os.WriteFile(config, []byte("[remote \"origin\"]\nurl = https://github.com/example/"+project+".git\n"), 0600); err != nil {
		t.Fatal(err)
	}
	return config
}

func TestRestoreScanRechecksPathPolicyAndGitConfig(t *testing.T) {
	requireRestoreGit(t)
	ctx := context.Background()
	root := t.TempDir()
	config := restoreCheckout(t, root, "a-target/nested", "project")
	restoreCheckout(t, root, "z-archive/another", "project")
	cache := &GitConfigCache{}
	observe := func() Report {
		t.Helper()
		report, err := ScanRestore(ctx, root, domain.Workspace{}, domain.LocalWorkspace{}, []string{"a-target/nested"}, cache)
		if err != nil || !report.Complete {
			t.Fatalf("incomplete fixture discovery: %v %+v", err, report.Diagnostics)
		}
		return report
	}
	repositoryNames := func(report Report) map[string]string {
		names := map[string]string{}
		for _, candidate := range report.Candidates {
			if candidate.GitHub != nil {
				names[candidate.Path] = candidate.GitHub.Name
			}
		}
		return names
	}
	first := observe()
	second := observe()
	if first.Visited != second.Visited || len(cache.entries) != 1 {
		t.Fatalf("identical configs should produce one cached parse, got %d", len(cache.entries))
	}
	if names := repositoryNames(second); len(names) != 2 || names["a-target/nested"] != "project" || names["z-archive/another"] != "project" {
		t.Fatalf("prioritized traversal skipped an alternative: %v", names)
	}
	previous, err := os.Stat(config)
	if err != nil {
		t.Fatal(err)
	}
	restoreCheckout(t, root, "a-target/nested", "changed")
	if err := os.Chtimes(config, previous.ModTime(), previous.ModTime()); err != nil {
		t.Fatal(err)
	}
	restoreCheckout(t, root, "local-new", "project")
	if names := repositoryNames(observe()); len(names) != 3 || names["a-target/nested"] != "changed" || names["local-new"] != "project" {
		t.Fatalf("warm review missed new path or same-size config edit: %v", names)
	}
	if err := os.WriteFile(filepath.Join(root, ".warigariignore"), []byte("z-archive/\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if names := repositoryNames(observe()); len(names) != 2 || names["z-archive/another"] != "" {
		t.Fatalf("warm review did not re-read ignore policy: %v", names)
	}
}

func TestRestoreScanPrioritizesIntendedPathWithinBudget(t *testing.T) {
	requireRestoreGit(t)
	root := t.TempDir()
	restoreCheckout(t, root, "a-selected/project", "project")
	restoreCheckout(t, root, "z-alternative/project", "project")
	limits := DefaultLimits
	limits.Candidates = 3
	preferred := map[string]bool{"a-selected": true, "a-selected/project": true}
	report, err := scanWorkspace(context.Background(), root, domain.Workspace{}, domain.LocalWorkspace{}, Options{}, limits, preferred, &GitConfigCache{})
	if err != nil || report.Complete || len(report.Candidates) != 3 {
		t.Fatalf("expected the scan to hit the candidate limit: %v %+v", err, report)
	}
	found := report.Candidates[1]
	if found.Path != "a-selected/project" || found.Kind != "repository" {
		t.Fatalf("the selected branch was not inspected first: %+v", report.Candidates)
	}
}

func BenchmarkRestoreScan(b *testing.B) {
	requireRestoreGit(b)
	for _, count := range []int{100, 500, 1000} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			root := b.TempDir()
			for i := range count {
				project := fmt.Sprintf("project-%04d", i)
				restoreCheckout(b, root, project, project)
			}
			ctx := context.Background()
			w, local := domain.Workspace{}, domain.LocalWorkspace{}
			paths := []string{"project-0000"}
			for _, mode := range []string{"baseline", "repeat"} {
				b.Run(mode, func(b *testing.B) {
					cache := &GitConfigCache{}
					if mode == "repeat" {
						warm, err := ScanRestore(ctx, root, w, local, paths, cache)
						if err != nil || !warm.Complete || len(cache.entries) != count {
							b.Fatalf("could not warm fixture: %v", err)
						}
					}
					b.ResetTimer()
					var report Report
					for range b.N {
						var err error
						if mode == "baseline" {
							report, err = Scan(ctx, root, w, local, Options{}, DefaultLimits)
						} else {
							report, err = ScanRestore(ctx, root, w, local, paths, cache)
						}
						if err != nil || !report.Complete || len(report.Candidates) != count {
							b.Fatalf("fixture scan: %v, %d candidates", err, len(report.Candidates))
						}
					}
					b.StopTimer()
					b.ReportMetric(float64(report.Visited), "entries/op")
				})
			}
		})
	}
}
