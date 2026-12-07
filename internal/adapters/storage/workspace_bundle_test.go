package storage

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"warigari/internal/adapters/gitclient"
	"warigari/internal/domain"
)

func TestWorkspaceBundleRestoresTwoDevicesWithoutReplacingExistingFiles(t *testing.T) {
	ctx := t.Context()
	source, sourceRoot, workspace, repository := gitWorkspace(t)
	const canonical = "https://github.com/fixture/project.git"
	project := filepath.Join(sourceRoot, "project")
	remote := gitFixture(t, project, "remote", "get-url", "origin")
	head := gitFixture(t, project, "rev-parse", "HEAD")
	gitFixture(t, project, "remote", "set-url", "origin", canonical)
	if err := setPinnedFixtureCatalog(t, source, workspace, false); err != nil {
		t.Fatal(err)
	}
	mapped := domain.ID("repo")
	if err := source.locked(ctx, true, func(data *os.Root) error {
		view, err := source.loadBase(data, true)
		if err != nil {
			return err
		}
		next := domain.Clone(view.Snapshot)
		w, _ := next.Find(workspace)
		w.Repositories = append(w.Repositories, domain.Repository{ID: mapped, DirectoryName: "gitlab"})
		return source.commit(data, view, next)
	}); err != nil {
		t.Fatal(err)
	}
	mapping, empty := "fixture/team/project", ""
	if _, err := source.GitLabProject(ctx, workspace, mapped, &mapping, &empty); err != nil {
		t.Fatal(err)
	}
	client := &gitclient.Client{Run: func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
		clone := false
		for i, arg := range args {
			clone = clone || arg == "clone"
			if arg == canonical || arg == "git@github.com:fixture/project.git" {
				args[i] = remote
			}
		}
		out, err := gitclient.Execute(ctx, tool, dir, args...)
		if err == nil && clone {
			_, err = gitclient.Execute(ctx, tool, dir, "remote", "set-url", "origin", canonical)
		}
		return out, err
	}}
	source.Git = client
	bundle, err := source.ExportWorkspaceBundle(ctx, workspace, "", []string{repository}, []string{mapped}, "ssh")
	if err != nil || bundle.Manifest == nil || bundle.Manifest.Entries[0].Transport != "ssh" {
		t.Fatalf("SSH bundle export failed: %+v: %v", bundle.Manifest, err)
	}
	raw, err := domain.Encode(bundle)
	if err != nil || bytes.Contains(raw, []byte(sourceRoot)) || bytes.Contains(raw, []byte("localState")) {
		t.Fatalf("portable bundle contains device data: %v", err)
	}
	for _, existing := range []bool{true, false} {
		name := "empty root"
		if existing {
			name = "dirty existing checkout"
		}
		t.Run(name, func(t *testing.T) {
			target, err := New(filepath.Join(t.TempDir(), "data"), source.Validator)
			if err != nil {
				t.Fatal(err)
			}
			target.Git = client
			local := t.TempDir()
			destination := filepath.Join(local, "project")
			preview, err := target.ImportWorkspaceBundle(ctx, raw, "structure", "", nil)
			if err != nil {
				t.Fatal(err)
			}
			review := preview.(WorkspaceBundleReview)
			if review.Applied || review.Pins != 1 || review.Mappings != 1 {
				t.Fatalf("unexpected workspace preview: %+v", review)
			}
			if _, err := os.Stat(target.Directory); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("preview initialized the device: %v", err)
			}
			_, err = target.ImportWorkspaceBundle(ctx, append(bytes.Clone(raw), '\n'), "structure", review.Review, nil)
			requireCode(t, err, "PLAN_STALE")
			if _, err := target.ImportWorkspaceBundle(ctx, raw, "structure", review.Review, nil); err != nil {
				t.Fatal(err)
			}
			mappings, err := target.ImportWorkspaceBundle(ctx, raw, "mappings", "", nil)
			if err != nil || mappings.(GitLabTransferReview).Entries[0].State != "ready" {
				t.Fatalf("mapping preview = %+v: %v", mappings, err)
			}
			approval := mappings.(GitLabTransferReview).Review
			if _, err := target.ImportWorkspaceBundle(ctx, raw, "mappings", approval, []string{mapped}); err != nil {
				t.Fatal(err)
			}
			if _, err := target.Execute(ctx, change("workspace.attach", workspace, map[string]any{"root": local})); err != nil {
				t.Fatal(err)
			}
			if existing {
				gitFixture(t, local, "clone", remote, destination)
				gitFixture(t, destination, "switch", "-c", "local-work")
				gitFixture(t, destination, "remote", "set-url", "origin", canonical)
				if err := os.WriteFile(filepath.Join(destination, "draft.txt"), []byte("keep"), 0600); err != nil {
					t.Fatal(err)
				}
			}

			result, err := target.ImportWorkspaceBundle(ctx, raw, "checkouts", "", nil)
			if err != nil {
				t.Fatal(err)
			}
			guide := result.(PinnedRestoreNext)
			if existing {
				if guide.Actions[0].Kind != "choose-checkout" || len(guide.Entries[0].Checkouts) != 1 {
					t.Fatalf("existing checkout guidance: %+v", guide)
				}
				match := guide.Entries[0].Checkouts[0]
				if _, err := target.Execute(ctx, change("repo.bind", workspace, map[string]any{
					"repositoryId": repository, "relativePath": match.Path, "expectedDirectoryIdentity": match.DirectoryIdentity,
					"expectedRemote": "github.com/fixture/project", "expectedCommit": head,
				})); err != nil {
					t.Fatal(err)
				}
				draft, err := os.ReadFile(filepath.Join(destination, "draft.txt"))
				if err != nil || string(draft) != "keep" || gitFixture(t, destination, "branch", "--show-current") != "local-work" {
					t.Fatal("the existing branch or draft changed")
				}
			} else {
				if guide.Actions[0].Kind != "preview-clone" {
					t.Fatalf("empty checkout guidance: %+v", guide)
				}
				if _, err := os.Stat(destination); !errors.Is(err, os.ErrNotExist) {
					t.Fatal("preview changed the empty root")
				}
				args := map[string]any{"repositoryIds": []string{repository}, "expectedRemote": "github.com/fixture/project", "checkoutRevision": head, "transport": guide.Entries[0].Transport}
				plan, err := target.GitPrepare(ctx, change("repo.clone", workspace, args), true)
				if err != nil {
					t.Fatal(err)
				}
				batch, err := target.GitApply(ctx, plan, domain.ID("req"), domain.Hash(args))
				if err != nil || batch.State != "succeeded" {
					t.Fatalf("pinned clone = %s: %v", batch.State, err)
				}
			}
			if gitFixture(t, destination, "rev-parse", "HEAD") != head {
				t.Fatal("destination has the wrong commit")
			}
			reopened, err := New(target.Directory, target.Validator)
			if err != nil {
				t.Fatal(err)
			}
			result, err = reopened.ImportWorkspaceBundle(ctx, raw, "checkouts", "", nil)
			if err != nil || result.(PinnedRestoreNext).Actions[0].Kind != "connected" {
				t.Fatalf("reopened bundle did not identify completed work: %+v: %v", result, err)
			}
		})
	}
}
