package storage

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"warigari/internal/adapters/gitclient"
	"warigari/internal/adapters/gitremote"
	"warigari/internal/domain"
)

func TestGitLabNewCloneTracksBranchAndPersistsItsSource(t *testing.T) {
	_, sourceRoot, _, _ := gitWorkspace(t)
	source := filepath.Join(sourceRoot, "project")
	bare := gitFixture(t, source, "remote", "get-url", "origin")
	gitFixture(t, source, "push", "origin", "HEAD:refs/heads/feature/review")
	project, branch := "team/subgroup/project", "feature/review"
	remote := "https://gitlab.com/" + project + ".git"
	for _, tc := range []struct {
		version    int
		registered bool
	}{
		{1, false}, {2, false}, {1, true}, {2, true},
	} {
		t.Run(fmt.Sprintf("v%d/registered=%t", tc.version, tc.registered), func(t *testing.T) {
			version := tc.version
			s, root, workspace := registeredFixture(t)
			ctx := context.WithValue(t.Context(), approvedJobContextKey{}, domain.ID("req"))
			var existingID string
			if version == 2 || tc.registered {
				err := s.locked(ctx, true, func(data *os.Root) error {
					before, err := s.loadBase(data, false)
					if err != nil {
						return err
					}
					target := domain.Clone(before.Snapshot)
					var shared map[string]string
					if tc.registered {
						existingID = domain.ID("repo")
						w, _ := target.Find(workspace)
						w.Repositories = append(w.Repositories, domain.Repository{
							ID: existingID, DirectoryName: "project", Tags: []string{},
						})
						shared = map[string]string{existingID: project}
					}
					if version == 2 {
						target.Catalog = domain.UpgradeCatalog(target.Catalog, shared)
					}
					if err := s.commit(data, before, target); err != nil {
						return err
					}
					if tc.registered && version == 1 {
						return writeGitLabMapping(data, GitLabMapping{1, existingID, project})
					}
					return nil
				})
				if err != nil {
					t.Fatal(err)
				}
			}
			clones := 0
			s.Git = &gitclient.Client{Run: func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
				if tool != "git" {
					t.Fatalf("Git transport unexpectedly required %s", tool)
				}
				if !slices.Contains(args, "clone") {
					return gitclient.Execute(ctx, tool, dir, args...)
				}
				clones++
				if args[len(args)-2] != remote || !slices.Contains(args, "--branch="+branch) {
					t.Fatalf("clone did not use the reviewed route and branch: %v", args)
				}
				args[len(args)-2] = bare
				raw, err := gitclient.Execute(ctx, tool, dir, args...)
				if err == nil {
					gitFixture(t, dir, "remote", "set-url", "origin", remote)
				}
				return raw, err
			}}
			args := map[string]any{"gitlab": project, "branch": branch, "categoryId": nil}
			if tc.registered {
				args = map[string]any{"repositoryIds": []string{existingID}, "branch": branch, "expectedRemote": "gitlab.com/" + project}
			}
			plan, err := s.GitPrepare(ctx, change("repo.clone", workspace, args), true)
			if err != nil || len(plan.Targets) != 1 || plan.Targets[0].Error != nil || clones != 0 {
				t.Fatalf("plan was blocked or ran Git: %+v %v", plan.Targets, err)
			}
			id := plan.Targets[0].Repository.ID
			if tc.registered && id != existingID {
				t.Fatalf("selected clone created a new placement: %s", id)
			}
			loaded, err := s.GitPlan(ctx, plan.Plan.ID)
			if err != nil || loaded == nil {
				t.Fatalf("saved plan could not be read: %v", err)
			}
			batch, err := s.GitApply(ctx, *loaded, domain.ID("req"), domain.Hash("clone"))
			if err != nil || batch.State != "succeeded" || clones != 1 {
				t.Fatalf("clone failed: %+v %v", batch.Items, err)
			}
			if got := gitFixture(t, filepath.Join(root, "project"), "symbolic-ref", "--short", "HEAD"); got != branch {
				t.Fatalf("checkout branch %s", got)
			}
			view, err := s.Load(ctx)
			if err != nil {
				t.Fatal(err)
			}
			w, local := view.Snapshot.Find(workspace)
			repo := editRepo(w, id)
			if repo == nil || binding(local, id) == nil || (repo.Source != nil) != (version == 2) {
				t.Fatalf("wrong published catalog for v%d: %+v", version, repo)
			}
			matches, err := s.gitLabPlacementMatches(ctx, workspace, project)
			if err != nil || len(matches.Matches) != 1 || matches.Matches[0].Problem != nil || matches.Matches[0].Repository.ActualPath == nil {
				t.Fatalf("the cloned checkout must appear as an existing placement: %+v %v", matches, err)
			}
			again, err := s.GitPrepare(ctx, change("repo.clone", workspace, map[string]any{
				"repositoryIds": []string{id}, "expectedRemote": "gitlab.com/" + project, "branch": branch,
			}), true)
			if err != nil || len(again.Targets) != 1 || again.Targets[0].Error == nil || clones != 1 {
				t.Fatalf("a clone over a linked checkout must be blocked: %+v %v", again.Targets, err)
			}
			err = s.locked(ctx, false, func(data *os.Root) error {
				saved, err := readGitLabMapping(data, id)
				if err != nil || (saved.Project == project) != (version == 1) {
					t.Fatalf("wrong device mapping for v%d: %+v %v", version, saved, err)
				}
				route, err := repositorySource(data, *repo)
				if err != nil || gitremote.ProjectKey(route.Origin) != "gitlab.com/"+project {
					t.Fatalf("wrong resolved source %+v: %v", route, err)
				}
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}
