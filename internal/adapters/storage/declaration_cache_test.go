package storage

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"warigari/internal/adapters/fileops"
	"warigari/internal/domain"
)

func TestDeclarationCacheRevalidatesEvidence(t *testing.T) {
	s, dir, ws, id, _ := handoffFixture(t)
	file := filepath.Join(dir, ".node-version")
	write := func(v string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(v), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("22.14.0")
	original, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	read := func(want string) {
		t.Helper()
		r, err := s.Environment(t.Context(), ws, EnvironmentOptions{IDs: []string{id}}, environmentFixtureTools())
		if err != nil || len(r.Actions) != 1 || r.Actions[0].Version != want {
			t.Fatalf("%+v %v", r.Actions, err)
		}
		r.Readiness.Projects[0].Environment.Sources[0].Tools[0].Versions[0] = "mutated"
	}
	read("22.14.0")
	read("22.14.0")
	write("18.20.0")
	if err := os.Chtimes(file, original.ModTime(), original.ModTime()); err != nil {
		t.Fatal(err)
	}
	read("18.20.0")
	if err := os.Rename(file, file+".old"); err != nil {
		t.Fatal(err)
	}
	write("18.20.0")
	read("18.20.0")
	if s.declarations.hits != 1 || s.declarations.misses != 3 {
		t.Fatalf("hits %d misses %d", s.declarations.hits, s.declarations.misses)
	}
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	r, err := s.Environment(t.Context(), ws, EnvironmentOptions{IDs: []string{id}}, environmentFixtureTools())
	if err != nil || len(r.Actions) != 0 {
		t.Fatalf("deleted requirement reused: %+v %v", r.Actions, err)
	}
}

func BenchmarkDeclarationSizes(b *testing.B) {
	for _, size := range []int{100, 500, 1000, 2048} {
		b.Run(strconv.Itoa(size), func(b *testing.B) { benchmarkDeclarations(b, size) })
	}
}
func BenchmarkDeclarations500(b *testing.B) { benchmarkDeclarations(b, 500) }
func benchmarkDeclarations(b *testing.B, size int) {
	base := b.TempDir()
	root, err := os.OpenRoot(base)
	if err != nil {
		b.Fatal(err)
	}
	defer root.Close()
	rows := make([]domain.Binding, size)
	for i := range rows {
		path := fmt.Sprintf("app-%03d", i)
		if err := root.Mkdir(path, 0700); err != nil {
			b.Fatal(err)
		}
		for name, value := range map[string]string{
			"package.json":   `{"engines":{"node":">=18"},"description":"` + strings.Repeat("a", 2048) + `"}`,
			"go.mod":         "module example.com/app\n\ngo 1.24.0\n",
			".node-version":  "22.14.0",
			"pyproject.toml": "[project]\nrequires-python = '>=3.11, <3.13'",
			"mise.toml":      "[tools]\npython = '3.12.6'",
			"bun.lock":       "{}",
		} {
			if err := os.WriteFile(filepath.Join(base, path, name), []byte(value), 0600); err != nil {
				b.Fatal(err)
			}
		}
		id, err := fileops.ID(root, path)
		if err != nil {
			b.Fatal(err)
		}
		digest := domain.Digest([]byte(id))
		rows[i] = domain.Binding{ActualPath: path, DirectoryIdentity: &digest}
	}
	input := make([]*domain.Binding, len(rows))
	for i := range rows {
		input[i] = &rows[i]
	}
	for _, mode := range []string{"cold", "warm", "parallel"} {
		b.Run(mode, func(b *testing.B) {
			cache := &declarationCache{}
			scan := func() {
				check := projectToolCheck{cache: cache, found: map[string]string{}, lookup: func(name string) (string, error) { return name, nil }}
				if mode == "parallel" {
					for _, env := range check.inspectMany(context.Background(), root, input) {
						if env == nil || len(env.Sources) != 6 {
							b.Fatal("missing declaration")
						}
					}
					return
				}
				for i := range rows {
					if len(check.inspect(context.Background(), root, &rows[i]).Sources) != 6 {
						b.Fatal("missing declaration")
					}
				}
			}
			scan()
			b.ResetTimer()
			for range b.N {
				if mode == "cold" {
					cache = &declarationCache{}
				}
				scan()
			}
			b.StopTimer()
			if mode != "cold" && cache.hits != uint64(5*size*b.N) {
				b.Fatal(cache.hits)
			}
			if mode == "cold" {
				b.ReportMetric(float64(cache.misses), "parses/op")
			} else {
				b.ReportMetric(float64(cache.misses-uint64(5*size))/float64(b.N), "parses/op")
			}
		})
	}
}

func TestParallelEnvironmentOrderAndProbeReuse(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	var input []*domain.Binding
	for i := range 20 {
		path := fmt.Sprint(i)
		if err = root.Mkdir(path, 0700); err != nil {
			t.Fatal(err)
		}
		id, err := fileops.ID(root, path)
		if err != nil {
			t.Fatal(err)
		}
		hash := domain.Digest([]byte(id))
		if err = os.WriteFile(filepath.Join(dir, path, ".node-version"), []byte(fmt.Sprintf("20.1.%d", i)), 0600); err != nil {
			t.Fatal(err)
		}
		input = append(input, &domain.Binding{ActualPath: path, DirectoryIdentity: &hash})
	}
	calls, lookups := 0, 0
	check := projectToolCheck{cache: &declarationCache{}, found: map[string]string{}, versions: map[string]ToolVersionReadiness{}, lookup: func(name string) (string, error) { lookups++; return name, nil }, probe: func(context.Context, string, string) ToolVersionReadiness {
		calls++
		return ToolVersionReadiness{State: "installed", Installed: "20.1.1"}
	}}
	for i, result := range check.inspectMany(t.Context(), root, input) {
		if result == nil || len(result.Sources) != 1 || result.Sources[0].Tools[0].Versions[0] != fmt.Sprintf("20.1.%d", i) {
			t.Fatal(i, result)
		}
	}
	if calls != 1 || lookups != 1 {
		t.Fatal(calls, lookups)
	}
}
