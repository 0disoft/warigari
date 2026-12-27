package discovery

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"warigari/internal/domain"
)

func BenchmarkScanRecursiveExclusions(b *testing.B) {
	root := b.TempDir()
	parent := filepath.Join(root, "dev", "tools", "packages", "apps", "client", "src", "modules")
	for i := range 900 {
		if err := os.MkdirAll(filepath.Join(parent, fmt.Sprintf("module-%03d", i)), 0700); err != nil {
			b.Fatal(err)
		}
	}
	var options Options
	for i := range 64 {
		options.Exclude = append(options.Exclude, fmt.Sprintf("**/module-%03d/", i))
	}
	b.ReportAllocs()
	for b.Loop() {
		report, err := Scan(b.Context(), root, domain.Workspace{}, domain.LocalWorkspace{}, options, DefaultLimits)
		if err != nil || !report.Complete || len(report.Candidates) != 907-64 {
			b.Fatalf("unexpected scan: %d candidates, complete=%t, err=%v", len(report.Candidates), report.Complete, err)
		}
	}
}
