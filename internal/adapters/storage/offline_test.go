package storage

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
	"warigari/internal/domain"
)

func TestOfflineArchive(t *testing.T) {
	s, dir, ws, id, _ := handoffFixture(t)
	ctx := t.Context()
	temp := t.TempDir()
	full := filepath.Join(temp, "full.warigari")
	delta := filepath.Join(temp, "increment.warigari")
	if err := os.WriteFile(filepath.Join(dir, "private.txt"), []byte("untracked"), 0600); err != nil {
		t.Fatal(err)
	}
	export := func(out, base string) OfflinePackage {
		t.Helper()
		p, err := s.ExportOffline(ctx, ws, []string{id}, out, base, "", environmentFixtureTools())
		if err != nil || p.Review == "" {
			t.Fatalf("preview %v %+v", err, p)
		}
		if _, err = os.Stat(out); !os.IsNotExist(err) {
			t.Fatal("preview wrote output")
		}
		p, err = s.ExportOffline(ctx, ws, []string{id}, out, base, p.Review, environmentFixtureTools())
		if err != nil || !p.Written {
			t.Fatalf("export %v %+v", err, p)
		}
		return p
	}
	first := export(full, "")
	if first.Estimated <= 0 || !*first.Environments[id].Dirty {
		t.Fatal(first)
	}
	if _, err := s.ExportOffline(ctx, ws, []string{id}, full, "", first.Review, environmentFixtureTools()); err == nil {
		t.Fatal("overwrote package")
	}
	same := export(filepath.Join(temp, "same.warigari"), full)
	if same.Estimated != 0 || same.Objects[0].Parent != first.Objects[0].Commit {
		t.Fatal(same)
	}
	gitFixture(t, dir, "commit", "--allow-empty", "-m", "second")
	next := export(delta, full)
	if next.Objects[0].Parent != first.Objects[0].Commit {
		t.Fatal(next)
	}
	unexpected := func(context.Context, OfflinePackage) error { t.Fatal("unverified package"); return nil }
	if err := s.OpenOffline(ctx, delta, "", unexpected); err == nil {
		t.Fatal("missing prerequisite")
	}
	target, root := fixtureStore(t)
	err := target.OpenOffline(ctx, delta, full, func(ctx context.Context, p OfflinePackage) error {
		preview, err := target.ImportOffline(ctx, p, "")
		if err != nil {
			return err
		}
		applied, err := target.ImportOffline(ctx, p, preview.Review)
		if err != nil {
			return err
		}
		if !applied.Applied || applied.Repositories != 1 {
			t.Fatal(applied)
		}
		if _, err = target.Execute(ctx, change("workspace.attach", ws, map[string]any{"root": root})); err != nil {
			return err
		}
		check, err := target.RestoreOffline(ctx, p, "", nil)
		if err != nil {
			return err
		}
		if check.Projects[0].Action != "clone" {
			t.Fatal(check)
		}
		run := func(ctx context.Context, ws, plan string) (string, error) {
			gp, e := target.GitPlan(ctx, plan)
			if e != nil {
				return "", e
			}
			job := domain.ID("req")
			intent, _ := json.Marshal(map[string]any{"command": "plan.apply", "workspaceId": ws, "arguments": map[string]any{"planId": plan}})
			if _, e = target.SubmitApprovedJob(ctx, job, intent); e != nil {
				return job, e
			}
			_, e = target.RunApprovedJob(ctx, job, func(ctx context.Context, j ApprovedJob) (json.RawMessage, error) {
				batch, e := target.GitApply(ctx, *gp, job, domain.Hash(intent))
				if e != nil {
					return nil, e
				}
				if batch.State != "succeeded" {
					t.Fatalf("batch %+v %+v", batch.Items, batch.Items[0].Error)
				}
				return json.Marshal(map[string]any{"apiVersion": 1, "requestId": job, "ok": true, "status": "succeeded", "data": map[string]any{}, "errors": []string{}})
			})
			return job, e
		}
		interrupted, err := target.RestoreOffline(ctx, p, check.Review, func(ctx context.Context, ws, plan string) (string, error) {
			gp, e := target.GitPlan(ctx, plan)
			if e != nil {
				return "", e
			}
			_, e = target.GitApply(t.Context(), *gp, domain.ID("req"), domain.Hash(plan))
			requireCode(t, e, "PLAN_BLOCKED")
			return "", domain.Fail("CANCELLED", "Stopped before job submission.")
		})
		if err != nil || interrupted.Projects[0].Action != "failed" {
			t.Fatal(interrupted, err)
		}
		check, err = target.RestoreOffline(ctx, p, "", nil)
		if err != nil {
			return err
		}
		restored, err := target.RestoreOffline(ctx, p, check.Review, run)
		if err != nil {
			return err
		}
		if restored.Projects[0].Action != "restored" {
			t.Fatalf("%+v %+v", restored, restored.Projects[0].Problem)
		}
		dst := filepath.Join(root, "project")
		if gitFixture(t, dst, "rev-parse", "HEAD") != next.Objects[0].Commit {
			t.Fatal("wrong HEAD")
		}
		if refs := gitFixture(t, dst, "for-each-ref", "--format=%(refname)", "refs/heads", "refs/remotes"); refs != "" {
			t.Fatalf("temporary branches leaked into restored checkout: %s", refs)
		}
		if origin := gitFixture(t, dst, "config", "--get", "remote.origin.url"); origin != "https://github.com/fixture/project.git" {
			t.Fatalf("wrong origin: %s", origin)
		}
		if _, e := os.Stat(filepath.Join(dst, "private.txt")); !os.IsNotExist(e) {
			t.Fatal("untracked data transferred")
		}
		if e := os.WriteFile(filepath.Join(dst, "file"), []byte("local"), 0600); e != nil {
			return e
		}
		resume, err := target.RestoreOffline(ctx, p, "", nil)
		if err != nil {
			return err
		}
		if resume.Projects[0].Action != "reuse" {
			t.Fatal(resume)
		}
		if _, err = target.RestoreOffline(ctx, p, resume.Review, nil); err != nil {
			return err
		}
		if raw, e := os.ReadFile(filepath.Join(dst, "file")); e != nil || string(raw) != "local" {
			t.Fatal("lost work")
		}
		report, err := target.CompareOffline(ctx, p, environmentFixtureTools(), true, filepath.Join(temp, "compare.html"))
		if err != nil {
			return err
		}
		if report.Placed != 1 || report.Matched != 1 || report.Dirty != 1 || len(report.Rows) != 1 {
			t.Fatal(report)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(full)
	if err != nil {
		t.Fatal(err)
	}
	raw[len(raw)/3] ^= 1
	if err = os.WriteFile(full, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err = s.OpenOffline(ctx, full, "", unexpected); err == nil {
		t.Fatal("accepted corruption")
	}
}

func TestOfflineLockfileKeepsObservedVersion(t *testing.T) {
	s, dir, ws, id, _ := handoffFixture(t)
	ctx := t.Context()
	for name, data := range map[string]string{"package.json": "{\"packageManager\":\"bun@1.4.5\"}", "bun.lock": "{}"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	gitFixture(t, dir, "add", "package.json", "bun.lock")
	gitFixture(t, dir, "commit", "-m", "Pin package manager")
	tools := environmentFixtureTools()
	tools.Lookup = func(name string) (string, error) { return name, nil }
	tools.Probe = func(context.Context, string, string) ToolVersionReadiness {
		return ToolVersionReadiness{State: "installed", Installed: "1.4.5"}
	}
	p, err := s.ExportOffline(ctx, ws, []string{id}, "", "", "", tools)
	if err != nil {
		t.Fatal(err)
	}
	if got := p.Environments[id].Tools["bun"]; got != "1.4.5" {
		t.Fatalf("observed bun version lost: %q", got)
	}
	comparison, err := s.CompareOffline(ctx, p, tools, true, "")
	if err != nil || comparison.RuntimeCount != 1 || comparison.RuntimeMatches != 1 || len(comparison.Rows) != 0 {
		t.Fatalf("same runtime reported as different: %+v %v", comparison, err)
	}
}

func TestOfflineManagedAliasesCountOnce(t *testing.T) {
	s, dir, ws, id, _ := handoffFixture(t)
	ctx := t.Context()
	if err := os.WriteFile(filepath.Join(dir, ".tool-versions"), []byte("nodejs 22.14.0\ngolang 1.25.1\n"), 0600); err != nil {
		t.Fatal(err)
	}
	gitFixture(t, dir, "add", ".tool-versions")
	gitFixture(t, dir, "commit", "-m", "Use runtime aliases")
	tools := environmentFixtureTools()
	tools.Managed = func(_ context.Context, _, _, name, version string) string {
		return filepath.Join(dir, "managed", version, name)
	}
	p, err := s.ExportOffline(ctx, ws, []string{id}, "", "", "", tools)
	if err != nil {
		t.Fatal(err)
	}
	env := p.Environments[id]
	if len(env.Tools) != 2 || env.Tools["node"] != "22.14.0" || env.Tools["go"] != "1.25.1" {
		t.Fatalf("unexpected managed tools: %#v", env.Tools)
	}
	// Previous packages can contain both an ambient alias and the managed runtime.
	env.Tools = map[string]string{"nodejs": "20.0.0", "node": "22.14.0", "golang": "1.25.1"}
	p.Environments[id] = env
	comparison, err := s.CompareOffline(ctx, p, tools, true, "")
	if err != nil || comparison.RuntimeCount != 2 || comparison.RuntimeMatches != 2 || len(comparison.Rows) != 0 {
		t.Fatalf("alias comparison: %+v %v", comparison, err)
	}
}

func TestOfflineCompareBoundCheckoutOutsideTarget(t *testing.T) {
	s, dir, ws, id, _ := handoffFixture(t)
	ctx := t.Context()
	tools := environmentFixtureTools()
	p, err := s.ExportOffline(ctx, ws, []string{id}, "", "", "", tools)
	if err != nil {
		t.Fatal(err)
	}
	// The catalog still targets project, while the verified device binding
	// points at a moved checkout. There is no checkout at the pinned path.
	if err = os.Rename(dir, filepath.Join(filepath.Dir(dir), "moved")); err != nil {
		t.Fatal(err)
	}
	err = s.locked(ctx, true, func(root *os.Root) error {
		view, e := s.loadBase(root, false)
		if e != nil {
			return e
		}
		next := domain.Clone(view.Snapshot)
		_, local := next.Find(ws)
		binding(local, id).ActualPath = "moved"
		return s.commit(root, view, next)
	})
	if err != nil {
		t.Fatal(err)
	}
	rows, err := s.ReviewPinnedRestore(ctx, ws, p.Pins)
	if err != nil || len(rows) != 1 || rows[0].ActualPath != "moved" || rows[0].CurrentHead != rows[0].Revision {
		t.Fatalf("bound review: %+v %v", rows, err)
	}
	report, err := s.CompareOffline(ctx, p, tools, false, "")
	if err != nil || len(report.Rows) != 1 || report.Rows[0].Target != "unknown" || report.Matched != 0 || report.Placed != 0 {
		t.Fatalf("absent target: %+v %v", report, err)
	}
}

func TestOfflineCompareUsesTargetPathAmongUnboundCandidates(t *testing.T) {
	s, dir, ws, id, _ := handoffFixture(t)
	ctx := t.Context()
	tools := environmentFixtureTools()
	p, err := s.ExportOffline(ctx, ws, []string{id}, "", "", "", tools)
	if err != nil {
		t.Fatal(err)
	}
	if err = setPinnedFixtureCatalog(t, s, ws, true); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(filepath.Dir(dir), "another")
	gitFixture(t, dir, "clone", "--no-hardlinks", dir, other)
	gitFixture(t, other, "remote", "set-url", "origin", "https://github.com/fixture/project.git")
	gitFixture(t, other, "-c", "user.name=Fixture", "-c", "user.email=fixture@example.invalid", "commit", "--allow-empty", "-m", "Other history")
	compare := func(want string, matches int) {
		t.Helper()
		r, e := s.CompareOffline(ctx, p, tools, true, "")
		if e != nil || len(r.Rows) != 1 || r.Rows[0].Target != want || r.Matched != matches || r.Placed != 0 {
			t.Fatalf("expected target %s and %d matches: %+v %v", want, matches, r, e)
		}
	}
	compare(gitFixture(t, dir, "rev-parse", "HEAD"), 1)
	gitFixture(t, dir, "commit", "--allow-empty", "-m", "Changed target")
	compare(gitFixture(t, dir, "rev-parse", "HEAD"), 0)
	if err = os.Rename(dir, filepath.Join(filepath.Dir(dir), "moved")); err != nil {
		t.Fatal(err)
	}
	compare("unknown", 0)
}

func TestOfflineCompareVerificationNeedsMatchingPlacement(t *testing.T) {
	s, dir, ws, id, _ := handoffFixture(t)
	ctx := t.Context()
	tools := environmentFixtureTools()
	const name = "REQUIRED_ENTRY"
	if _, err := s.SaveEnvironment(ctx, ws, id, nil, []string{name}); err != nil {
		t.Fatal(err)
	}
	gitFixture(t, dir, "add", environmentFile)
	gitFixture(t, dir, "commit", "-m", "Declare required credential")
	p, err := s.ExportOffline(ctx, ws, []string{id}, "", "", "", tools)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "local.txt"), []byte("dirty"), 0600); err != nil {
		t.Fatal(err)
	}
	check := func(action, next string) {
		t.Helper()
		r, err := s.CompareOffline(ctx, p, tools, true, "")
		if err != nil || len(r.Rows) != 1 || r.Rows[0].Action != action || r.Rows[0].Next != next || len(r.Rows[0].Issues) == 0 {
			t.Fatalf("expected %s with next %q, got %+v (%v)", action, next, r.Rows, err)
		}
		if r.Required != 1 || r.Available != 0 || r.Rows[0].Credentials[name] != "unavailable" {
			t.Errorf("%s: expected unavailable credential on an unconnected device, got %+v", action, r)
		}
	}
	check("reuse", "wrgr environment verify --workspace "+ws+" --repo "+id+" --json")
	for _, action := range []string{"identity-conflict", "missing-entry"} {
		err := s.locked(ctx, true, func(root *os.Root) error {
			view, err := s.loadBase(root, false)
			if err != nil {
				return err
			}
			target := domain.Clone(view.Snapshot)
			w, local := target.Find(ws)
			local.Bindings = []domain.Binding{}
			if action == "identity-conflict" {
				w.Repositories[0].GitHub.Name = "different"
			} else {
				w.Repositories = []domain.Repository{}
			}
			return s.commit(root, view, target)
		})
		if err != nil {
			t.Fatal(err)
		}
		check(action, "")
	}
}
