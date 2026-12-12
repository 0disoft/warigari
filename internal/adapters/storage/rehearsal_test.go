package storage

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	syncatomic "sync/atomic"
	"testing"

	"warigari/internal/adapters/gitclient"
	"warigari/internal/domain"
)

func TestMigrationRehearsalPreservesDirtyCheckoutAndEmptyRoot(t *testing.T) {
	ctx := t.Context()
	source, sourceRoot, workspaceID, repositoryID := gitWorkspace(t)
	checkout := filepath.Join(sourceRoot, "project")
	bare := gitFixture(t, checkout, "remote", "get-url", "origin")
	head := gitFixture(t, checkout, "rev-parse", "HEAD")
	const remote = "https://github.com/fixture/project.git"
	gitFixture(t, checkout, "remote", "set-url", "origin", remote)
	if err := setPinnedFixtureCatalog(t, source, workspaceID, false); err != nil {
		t.Fatal(err)
	}
	bundle, err := source.ExportWorkspaceBundle(ctx, workspaceID, "", nil, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	bundle.Manifest = &RestoreManifest{Format: restoreManifestFormat, Version: 1, Entries: []RestorePin{
		{RepositoryID: repositoryID, Path: "project", Remote: "github.com/fixture/project", Revision: head, Transport: "ssh"},
	}}
	document, _ := domain.Encode(bundle)
	tools := map[string]string{"git": "available", "gh": "missing", "ssh": "available"}
	lookup := func(name string) (string, error) {
		if name == "bun" {
			return "", os.ErrNotExist
		}
		return name, nil
	}
	for _, scenario := range []string{"empty", "dirty", "wrong-commit"} {
		t.Run(scenario, func(t *testing.T) {
			target, err := New(filepath.Join(t.TempDir(), "data"), source.Validator)
			if err != nil {
				t.Fatal(err)
			}
			root := t.TempDir()
			var status string
			box := filepath.Join(root, "project")
			if scenario != "empty" {
				gitFixture(t, root, "clone", bare, box)
				gitFixture(t, box, "remote", "set-url", "origin", remote)
				if scenario == "wrong-commit" {
					gitFixture(t, box, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--allow-empty", "-m", "different checkout")
				}
				if err := os.WriteFile(filepath.Join(box, "file"), []byte("local edit"), 0600); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(box, "package.json"), []byte("{\"packageManager\":\"bun@1.4.5\"}"), 0600); err != nil {
					t.Fatal(err)
				}
				status = gitFixture(t, box, "status", "--porcelain")
			}
			var probes syncatomic.Int32
			target.Git = &gitclient.Client{Run: func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
				if slices.Contains(args, "ls-remote") {
					probes.Add(1)
					if _, err := os.Stat(dir); err != nil || !slices.Contains(args, "git@github.com:fixture/project.git") {
						t.Errorf("remote check did not use an existing directory and the reviewed SSH route: %v", err)
					}
					return nil, domain.Fail("AUTH_REQUIRED", "private repo")
				}
				for _, operation := range []string{"clone", "checkout", "fetch", "pull", "push", "stash", "reset", "clean", "add"} {
					if slices.Contains(args, operation) {
						t.Errorf("rehearsal attempted Git mutation %s", operation)
						return nil, domain.Fail("GIT_FAILED", "fixture refuses mutations")
					}
				}
				return gitclient.Execute(ctx, tool, dir, args...)
			}}
			options := RehearsalOptions{Root: root, CredentialNames: []string{"CLOUDFLARE_API_TOKEN"}}
			report, err := target.Rehearse(ctx, "", document, options, tools, lookup, nil)
			if err != nil || report.Import == nil || report.Import.Applied || !report.Import.Created || len(report.Projects) != 1 || probes.Load() != 0 {
				t.Fatalf("offline rehearsal: %+v, %v", report, err)
			}
			project := report.Projects[0]
			if project.Transport != "ssh" || project.RemoteAccess != "not-checked" || project.RequiredRevision != head ||
				len(report.Credentials) != 1 || report.Credentials[0].State != "unavailable" {
				t.Fatalf("missing environment evidence: %+v, %+v", project, report.Credentials)
			}
			switch scenario {
			case "empty":
				if project.Action != "clone" || project.Environment != nil {
					t.Fatalf("empty root: %+v", project)
				}
				if entries, err := os.ReadDir(root); err != nil || len(entries) != 0 {
					t.Fatalf("rehearsal changed the empty root: %v %v", entries, err)
				}
			case "dirty", "wrong-commit":
				want := "link"
				if scenario == "wrong-commit" {
					want = "review"
				}
				if project.Action != want || project.Checkout != "project" || project.Dirty == nil || !*project.Dirty || project.Environment == nil ||
					project.Environment.Sources[0].Tools[0].Action != "install-tool" {
					t.Fatalf("existing checkout: %+v", project)
				}
				if got := gitFixture(t, box, "status", "--porcelain"); got != status {
					t.Fatalf("rehearsal changed the checkout: %s", got)
				}
			}
			options.CheckRemotes = true
			report, err = target.Rehearse(ctx, "", document, options, tools, lookup, nil)
			if err != nil || probes.Load() != 1 || report.Projects[0].RemoteAccess != "authentication-required" {
				t.Fatalf("opt-in remote result: %+v, %v", report, err)
			}
			if err := target.Validator.CheckTyped("workspace-rehearsal", report, nil); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(target.Directory); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("rehearsal initialized storage: %v", err)
			}
		})
	}
	// A rehearsal of an already attached workspace recognizes its native
	// binding, and a rehearsal of a different root never borrows that binding.
	report, err := source.Rehearse(ctx, workspaceID, nil, RehearsalOptions{}, tools, lookup, nil)
	if err != nil || report.Projects[0].Action != "reuse" {
		t.Fatalf("configured root: %+v, %v", report, err)
	}
	report, err = source.Rehearse(ctx, workspaceID, nil, RehearsalOptions{Root: t.TempDir()}, tools, lookup, nil)
	if err != nil || report.Projects[0].Action != "clone" {
		t.Fatalf("alternate root: %+v, %v", report, err)
	}
	raw, _ := domain.Encode(report)
	if strings.Contains(string(raw), bare) {
		t.Fatal("rehearsal exposed the fixture transport path")
	}
}

func TestRemoteRehearsalBatches(t *testing.T) {
	for _, count := range []int{32, 33, 128} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			origins := map[string]rehearsalOrigin{}
			var rows []RehearsalProject
			for i := range count {
				name := fmt.Sprintf("fixture/repo%d", i)
				origins[name] = rehearsalOrigin{source: domain.RepositorySource{Origin: &domain.ProjectRemote{Provider: "gitlab", Project: name}}}
				rows = append(rows, RehearsalProject{ID: name, Remote: "gitlab.com/" + name, Transport: "https", RemoteAccess: "not-checked"})
			}
			rows = append(rows, rows[0])
			var calls syncatomic.Int32
			store := Store{Directory: t.TempDir(), Git: &gitclient.Client{Run: func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
				if !slices.Contains(args, "ls-remote") {
					t.Errorf("unexpected call %v", args)
				}
				if calls.Add(1) == 1 {
					return nil, domain.Fail("AUTH_REQUIRED", "fixture")
				}
				return nil, nil
			}}}
			run := func(cursor string, all bool) *RemoteProgress {
				projects := slices.Clone(rows)
				p, err := store.checkRehearsalRemotes(t.Context(), projects, origins, "original", RehearsalOptions{CheckRemotes: true, RemoteCursor: cursor, AllBatches: all})
				if err != nil || p.Total != count || projects[0].RemoteAccess != projects[count].RemoteAccess {
					t.Fatalf("batch: %+v %v", p, err)
				}
				return p
			}
			p := run("", false)
			if p.Checked != 32 || p.Failed != 1 || calls.Load() != 32 || (p.NextCursor != "") != (count > 32) {
				t.Fatalf("first batch: %+v", p)
			}
			if count > 32 {
				opts := RehearsalOptions{CheckRemotes: true, RemoteCursor: p.NextCursor}
				if _, err := store.checkRehearsalRemotes(t.Context(), slices.Clone(rows), origins, "changed", opts); gitProblemCode(err) != "PLAN_STALE" {
					t.Fatalf("stale: %v", err)
				}
				ctx, cancel := context.WithCancel(t.Context())
				cancel()
				if _, err := store.checkRehearsalRemotes(ctx, slices.Clone(rows), origins, "original", opts); gitProblemCode(err) != "CANCELLED" {
					t.Fatalf("cancel: %v", err)
				}
				p = run(p.NextCursor, true)
			}
			if p.Checked != count || p.NextCursor != "" || p.RetryCursor == "" || int(calls.Load()) != count {
				t.Fatalf("resume: %+v calls %d", p, calls.Load())
			}
			p = run(p.RetryCursor, false)
			if p.Checked != count || p.Failed != 0 || p.RetryCursor != "" || int(calls.Load()) != count+1 {
				t.Fatalf("retry: %+v", p)
			}
			p = run("", true)
			if p.Checked != count || int(calls.Load()) != 2*count+1 {
				t.Fatalf("all: %+v", p)
			}
		})
	}
}
