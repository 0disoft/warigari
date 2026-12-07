package storage

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"warigari/internal/adapters/discovery"
	"warigari/internal/domain"
)

func TestScanRegistrationRecoversGitLabMappingWithCatalog(t *testing.T) {
	for _, point := range []string{"before-intent", "after-intent"} {
		t.Run(point, func(t *testing.T) {
			ctx := context.Background()
			s, root, workspaceID := registeredFixture(t)
			dir := filepath.Join(root, "parent", "gitlab")
			initRepository(t, dir)
			gitFixture(t, dir, "remote", "add", "origin", "git@gitlab.com:Team/Subgroup/Project.git")
			marker := filepath.Join(dir, "draft.txt")
			if err := os.WriteFile(marker, []byte("uncommitted"), 0600); err != nil {
				t.Fatal(err)
			}
			report, err := s.Scan(ctx, workspaceID, discovery.Options{})
			if err != nil {
				t.Fatal(err)
			}
			c := selected(t, report, "parent/gitlab")
			if c.Structure != "gitlab" || c.GitLab != "team/subgroup/project" || !c.Registerable {
				t.Fatalf("unexpected GitLab candidate: %+v", c)
			}
			registration := change("scan.register", workspaceID, map[string]any{
				"scanId": report.ID, "candidateIds": []string{c.ID},
			})
			plan, err := s.Prepare(ctx, registration, true)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := os.Stat(filepath.Join(s.Directory, "git-remotes", c.EntityID+".json")); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("preview wrote a mapping: %v", err)
			}

			req, digest := domain.ID("req"), domain.Hash("register GitLab checkout")
			interrupted := errors.New("simulated interruption")
			s.Fault = func(stage string) error {
				if stage == point {
					return interrupted
				}
				return nil
			}
			if _, err := s.Apply(ctx, plan.Plan.ID, req, digest); !errors.Is(err, interrupted) {
				t.Fatalf("expected interrupted apply, got %v", err)
			}
			s.Fault = nil
			if _, err := s.Load(ctx); err != nil {
				t.Fatal(err)
			}
			mapping, err := s.GitLabProject(ctx, workspaceID, c.EntityID, nil, nil)
			if point == "before-intent" {
				requireCode(t, err, "RESOURCE_NOT_FOUND")
			} else if err != nil || mapping.Project != c.GitLab {
				t.Fatalf("recovered catalog lost the GitLab mapping: %+v, %v", mapping, err)
			}
			if _, err := s.Apply(ctx, plan.Plan.ID, req, digest); err != nil {
				t.Fatal(err)
			}
			view, err := s.Load(ctx)
			if err != nil {
				t.Fatal(err)
			}
			w, local := view.Snapshot.Find(workspaceID)
			mapping, err = s.GitLabProject(ctx, workspaceID, c.EntityID, nil, nil)
			if err != nil || mapping.Project != c.GitLab || len(w.Repositories) != 1 || w.Repositories[0].GitHub != nil ||
				binding(local, c.EntityID) == nil || binding(local, c.EntityID).ActualPath != c.Path {
				t.Fatalf("registration lost its binding or identity: %+v, %v", mapping, err)
			}
			if contents, err := os.ReadFile(marker); err != nil || string(contents) != "uncommitted" {
				t.Fatalf("checkout contents changed: %q, %v", contents, err)
			}
		})
	}
}

func TestScanRegistrationReviewsMixedGitLabRemotes(t *testing.T) {
	ctx := context.Background()
	s, root, workspaceID := registeredFixture(t)
	dir := filepath.Join(root, "mixed")
	initRepository(t, dir)
	gitFixture(t, dir, "remote", "add", "upstream", "https://github.com/team/project.git")
	gitFixture(t, dir, "remote", "add", "origin", "https://gitlab.com/team/project.git")
	report, err := s.Scan(ctx, workspaceID, discovery.Options{})
	if err != nil {
		t.Fatal(err)
	}
	c := selected(t, report, "mixed")
	if c.Registerable || len(c.RemoteChoices()) != 1 || c.SelectGitLabRemote("origin") != "team/project" {
		t.Fatalf("expected explicitly reviewable GitHub and GitLab choices: %+v", c)
	}
	registration := change("scan.register", workspaceID, map[string]any{
		"scanId": report.ID, "candidateIds": []string{c.ID},
	})
	_, err = s.Prepare(ctx, registration, false)
	requireCode(t, err, "USER_SELECTION_REQUIRED")
	registration.Arguments["remoteChoices"] = map[string]string{c.ID: "origin"}
	plan, err := s.Prepare(ctx, registration, true)
	if err != nil {
		t.Fatal(err)
	}
	gitFixture(t, dir, "remote", "set-url", "origin", "https://gitlab.com/team/replacement.git")
	_, err = s.Apply(ctx, plan.Plan.ID, domain.ID("req"), domain.Hash("stale GitLab remote"))
	requireCode(t, err, "PLAN_STALE")
	_, err = s.GitLabProject(ctx, workspaceID, c.EntityID, nil, nil)
	requireCode(t, err, "RESOURCE_NOT_FOUND")

	gitFixture(t, dir, "remote", "set-url", "origin", "https://gitlab.com/team/project.git")
	if _, err := s.Apply(ctx, plan.Plan.ID, domain.ID("req"), domain.Hash("reviewed GitLab remote")); err != nil {
		t.Fatal(err)
	}
	mapping, err := s.GitLabProject(ctx, workspaceID, c.EntityID, nil, nil)
	if err != nil || mapping.Project != "team/project" {
		t.Fatalf("wrong mapping: %+v, %v", mapping, err)
	}
	reviewed, err := s.WorkspaceReadiness(ctx, workspaceID, []string{c.EntityID}, nil, map[string]string{"git": "available"}, nil)
	if err != nil || len(reviewed.Projects) != 1 || reviewed.Projects[0].State != "ready" {
		t.Fatalf("registered checkout was not recognized: %+v, %v", reviewed, err)
	}
}
