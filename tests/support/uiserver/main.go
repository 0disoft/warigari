//go:build warigari_e2e

// This fixture-only executable is never included in distribution packages.
package main

import (
	"context"
	"encoding/json"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"warigari/internal/adapters/cli"
	"warigari/internal/adapters/gitclient"
	"warigari/internal/adapters/storage"
	"warigari/internal/application"
	"warigari/internal/domain"
)

type fixture struct {
	Catalog string `json:"catalog"`
	Project string `json:"project"`
}

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	raw, e := os.ReadFile(os.Getenv("WARIGARI_TEST_FIXTURE_FILE"))
	var f fixture
	if e != nil || json.Unmarshal(raw, &f) != nil || !filepath.IsAbs(f.Catalog) || !filepath.IsAbs(f.Project) {
		panic("An explicit local transport fixture is required.")
	}
	v, e := domain.DefaultValidator()
	if e != nil {
		panic(e)
	}
	store, e := storage.New(os.Getenv("WARIGARI_DATA_DIR"), v)
	if e != nil {
		panic(e)
	}
	store.Git = &gitclient.Client{Run: func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
		if tool == "gh" {
			joined := strings.Join(args, " ")
			switch {
			case strings.HasPrefix(joined, "auth status"):
				return []byte(`{"hosts":{"github.com":[{"login":"developer","active":true,"state":"success","tokenSource":"keyring"}]}}`), nil
			case strings.HasPrefix(joined, "auth switch"):
				return nil, nil
			case strings.HasPrefix(joined, "repo view"):
				return []byte(`{"nameWithOwner":"developer/catalog","isPrivate":true,"viewerPermission":"ADMIN"}`), nil
			case strings.HasPrefix(joined, "api --method GET user/repos "):
				return []byte(`[{"nameWithOwner":"developer/catalog","isPrivate":true,"viewerPermission":"ADMIN"},{"nameWithOwner":"team/notes","isPrivate":true,"viewerPermission":"READ"}]`), nil
			case strings.HasPrefix(joined, "api --method GET repos/developer/catalog/branches "):
				return []byte(`["main","layout/backup"]`), nil
			case strings.HasPrefix(joined, "repo list developer --archived"):
				return []byte(`[{"nameWithOwner":"Developer/Project","isArchived":true},{"nameWithOwner":"developer/other","isArchived":true}]`), nil
			case strings.HasPrefix(joined, "repo list"):
				return []byte(`[{"nameWithOwner":"developer/catalog","isPrivate":true,"viewerPermission":"ADMIN"}]`), nil
			default:
				return nil, domain.Fail("ACCESS_DENIED", "This fixture permits no other GitHub API requests.")
			}
		}
		copyArgs := append([]string{}, args...)
		clone := false
		for i, arg := range copyArgs {
			if arg == "clone" {
				clone = true
			}
			switch arg {
			case "https://github.com/developer/catalog.git":
				copyArgs[i] = f.Catalog
			case "https://github.com/developer/project.git":
				copyArgs[i] = f.Project
			default:
				if strings.HasPrefix(arg, "https://github.com/") || strings.HasPrefix(arg, "git@github.com:") {
					return nil, domain.Fail("ACCESS_DENIED", "This fixture permits only its two local transports.")
				}
			}
		}
		copyArgs = append([]string{"-c", "protocol.allow=never", "-c", "protocol.file.allow=always", "-c", "url." + f.Project + ".insteadOf=https://github.com/developer/project.git"}, copyArgs...)
		out, e := gitclient.Execute(ctx, tool, dir, copyArgs...)
		if clone && e == nil {
			if _, e = gitclient.Execute(ctx, "git", dir, "remote", "set-url", "origin", "https://github.com/developer/project.git"); e != nil {
				return nil, e
			}
		}
		return out, e
	}}
	app := application.New()
	app.Store = store
	code := cli.Execute(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr, app)
	stop()
	os.Exit(code)
}
