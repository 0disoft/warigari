package storage

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"warigari/internal/adapters/gitclient"
	"warigari/internal/domain"
)

func TestProfileNetworkWindow(t *testing.T) {
	t.Setenv("WARIGARI_RESTORE_SHARE_OBJECTS", "1")
	store, _, ws, _ := gitWorkspace(t)
	var rows []RestoreProfileRow
	for i := range 6 {
		rows = append(rows, RestoreProfileRow{WorkspaceID: ws, Path: fmt.Sprint(i), Action: "clone", Origin: fmt.Sprintf("github.com/fixture/app-%d", i), RestoreProfileEntry: domain.RestoreProfileEntry{PlacementID: domain.ID("repo"), SourceID: domain.ID("src"), Commit: "1111111111111111111111111111111111111111"}})
	}
	for _, limit := range []int{1, 2, 4, 5} {
		t.Run(fmt.Sprint(limit), func(t *testing.T) {
			var urls sync.Map
			entered := make(chan string, len(rows))
			release := make(chan struct{})
			ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
			defer cancel()
			store.Git = &gitclient.Client{Run: func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
				switch {
				case slices.Contains(args, "--show-scope"):
					return nil, nil
				case slices.Contains(args, "--bare"):
					entered <- dir
					select {
					case <-release:
					case <-ctx.Done():
						return nil, ctx.Err()
					}
					urls.Store(dir, args[len(args)-2])
					pack := filepath.Join(dir, "objects", "pack")
					if err := os.MkdirAll(pack, 0700); err != nil {
						return nil, err
					}
					return nil, os.WriteFile(filepath.Join(pack, "test.pack"), []byte("pack"), 0600)
				case slices.Contains(args, "remote.origin.url"):
					url, ok := urls.Load(dir)
					if !ok {
						return nil, os.ErrNotExist
					}
					return []byte(url.(string)), nil
				}
				return nil, fmt.Errorf("unexpected Git command %v", args)
			}}
			pool := networkPool(rows, limit)
			if limit == 1 {
				if pool != nil {
					t.Fatal("unexpected parallel preparation")
				}
				return
			}
			defer pool.close()
			var traffic profileTraffic
			done := make(chan struct{})
			go func() { defer close(done); store.prepareProfileWindow(ctx, pool, rows, limit, &traffic) }()
			var dirs []string
			for range limit {
				select {
				case d := <-entered:
					dirs = append(dirs, d)
				case <-ctx.Done():
					<-done
					t.Fatal("network preparation did not reach configured parallelism")
				}
			}
			close(release)
			<-done
			if len(entered) != 0 || traffic.Prepared != limit || traffic.PackBytes != int64(4*limit) {
				t.Fatalf("traffic %+v, extra %d", traffic, len(entered))
			}
			pool.close()
			for _, d := range dirs {
				if _, err := os.Stat(d); !os.IsNotExist(err) {
					t.Fatal("scratch directory leaked")
				}
			}
		})
	}
	if _, err := networkLimit(9); err == nil {
		t.Fatal("accepted excessive concurrency")
	}
}

func TestProfileNetworkRealIndependentSources(t *testing.T) {
	t.Setenv("WARIGARI_RESTORE_SHARE_OBJECTS", "1")
	s, ws, ids, bare := setupFixtureProjects(t, 2, false)
	ctx := t.Context()
	migration, err := s.MigrateLocalCatalog(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.MigrateLocalCatalog(ctx, migration.Review); err != nil {
		t.Fatal(err)
	}
	view, err := s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	w, local := view.Snapshot.Find(ws)
	pin := gitFixture(t, bare, "rev-parse", "HEAD")
	var pins []domain.RestoreProfileEntry
	for _, repo := range w.Repositories {
		pins = append(pins, domain.RestoreProfileEntry{PlacementID: repo.ID, SourceID: repo.Source.ID, Commit: pin, Role: "origin"})
	}
	save := func(name string, entries []domain.RestoreProfileEntry) string {
		preview, err := s.EditRestoreProfile(ctx, "", name, "", "", entries, false)
		if err != nil {
			t.Fatal(err)
		}
		edit, err := s.EditRestoreProfile(ctx, "", name, "", preview.Review, entries, false)
		if err != nil {
			t.Fatal(err)
		}
		return edit.Profile.ID
	}
	both := save("Together", pins)
	a, b := save("First", pins[:1]), save("Last", pins[1:])
	s.Git = &gitclient.Client{Run: func(ctx context.Context, tool, dir string, args ...string) ([]byte, error) {
		if slices.Contains(args, "--show-scope") {
			return nil, nil
		}
		if slices.Contains(args, "clone") && !slices.Contains(args, "--local") {
			args = append([]string{"-c", "protocol.allow=never", "-c", "protocol.file.allow=always", "-c", fixtureRewrite(bare, "https://github.com/fixture/fixture-0000.git"), "-c", fixtureRewrite(bare, "https://github.com/fixture/fixture-0001.git")}, args...)
		}
		return gitclient.Execute(ctx, tool, dir, args...)
	}}
	input := SetupInput{Workspace: ws, Mode: "session", Profiles: []string{b, a}}
	plan, err := s.PlanSetup(ctx, input, environmentFixtureTools())
	if err != nil || plan.selectedProfile != b || len(plan.Batches) != 2 || plan.Items[0].ID != pins[1].PlacementID {
		t.Fatalf("bundle order %+v %v", plan, err)
	}
	input.Profiles = []string{both, a}
	_, err = s.PlanSetup(ctx, input, environmentFixtureTools())
	requireCode(t, err, "INVALID_ARGUMENT")
	review, err := s.ReviewRestoreProfile(ctx, both)
	if err != nil {
		t.Fatal(err)
	}
	run := profileJob(t, s, both, review.Review)
	if run.Prepared != 2 || run.NetworkLimit != 2 || run.PackBytes <= 0 || len(run.Items) != len(ids) {
		t.Fatalf("missing transfer evidence: %+v", run)
	}
	for _, item := range run.Items {
		if item.State != "succeeded" {
			t.Fatalf("%s: %+v", item.State, item.Problem)
		}
		if got := gitFixture(t, filepath.Join(local.Root, item.Path), "rev-parse", "HEAD"); got != pin {
			t.Fatal("incorrect pin", got)
		}
	}
	resumed, err := s.ContinueSetup(ctx, plan.ID, "resume", "", environmentFixtureTools())
	if err != nil || !resumed.Ready || resumed.Review != "" {
		t.Fatalf("bundle verification %+v %v", resumed, err)
	}
}

func TestAdaptiveWindow(t *testing.T) {
	if nextWindow(8, 8, 8, 5) != 4 || nextWindow(4, 8, 4, 4) != 5 || nextWindow(2, 2, 2, 0) != 2 || nextWindow(3, 6, 0, 0) != 3 {
		t.Fatal("network window")
	}
}
