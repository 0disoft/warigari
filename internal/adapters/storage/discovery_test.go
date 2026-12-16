package storage

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"warigari/internal/adapters/discovery"
	"warigari/internal/domain"
)

func initRepository(t *testing.T, root string) {
	t.Helper()
	cmd := exec.Command("git", "init", "--template=", "--initial-branch=main", root)
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(entry), "GIT_") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("fixture Git failed: %v: %s", err, output)
	}
}
func registeredFixture(t testing.TB) (*Store, string, string) {
	s, root := fixtureStore(t)
	r, err := s.Execute(context.Background(), change("workspace.create", "", map[string]any{"name": "Default", "root": root}))
	if err != nil {
		t.Fatal(err)
	}
	return s, root, r.WorkspaceID
}
func selected(t *testing.T, report discovery.Report, relative string) discovery.Candidate {
	t.Helper()
	for _, c := range report.Candidates {
		if c.Path == relative {
			return c
		}
	}
	t.Fatal("missing candidate", relative)
	return discovery.Candidate{}
}

func TestDiscoverySelectionRegistrationAndRepeatScanDeduplication(t *testing.T) {
	s, root, id := registeredFixture(t)
	ctx := context.Background()
	repo := filepath.Join(root, "personal", "project")
	initRepository(t, repo)
	if err := os.MkdirAll(filepath.Join(repo, "nested", "not-a-category"), 0700); err != nil {
		t.Fatal(err)
	}
	_ = os.MkdirAll(filepath.Join(root, "unselected"), 0700)
	_ = os.WriteFile(filepath.Join(root, ".warigariignore"), []byte("node_modules/\n"), 0600)
	before, _ := os.ReadFile(filepath.Join(repo, ".git", "config"))
	marker := filepath.Join(repo, "uncommitted.txt")
	_ = os.WriteFile(marker, []byte("unchanged"), 0600)
	report, err := s.Scan(ctx, id, discovery.Options{})
	if err != nil {
		t.Fatal(err)
	}
	view, _ := s.Load(ctx)
	w, _ := view.Snapshot.Find(id)
	if len(w.Categories) != 0 {
		t.Fatal("scan mutated catalog")
	}
	candidate := selected(t, report, "personal/project")
	c := change("scan.register", id, map[string]any{"scanId": report.ID, "candidateIds": []string{candidate.ID}})
	dry, err := s.Prepare(ctx, c, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(dry.Draft.Local.Workspaces[0].Bindings) != 2 {
		t.Fatal("required ancestors were not included")
	}
	c.RequestID = domain.ID("req")
	plan, err := s.Prepare(ctx, c, true)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Apply(ctx, plan.Plan.ID, domain.ID("req"), domain.Hash(plan.Plan.ID)); err != nil {
		t.Fatal(err)
	}
	view, err = s.Load(ctx)
	if err != nil {
		t.Fatal(err)
	}
	w, local := view.Snapshot.Find(id)
	if len(w.Categories) != 1 || len(w.Repositories) != 1 || len(local.Bindings) != 2 || w.Repositories[0].GitHub != nil {
		t.Fatal("registration did not preserve hierarchy and local-only status")
	}
	for _, b := range local.Bindings {
		if b.AppliedRevision == nil || *b.AppliedRevision != *local.TargetRevision {
			t.Fatal("successful registration reported unapplied")
		}
	}
	if len(w.Scan.Patterns) != 1 {
		t.Fatal("root ignore patterns not saved")
	}
	report, err = s.Scan(ctx, id, discovery.Options{})
	if err != nil {
		t.Fatal(err)
	}
	candidate = selected(t, report, "personal/project")
	if candidate.ExistingID == nil || !candidate.Registerable {
		t.Fatal("registered identity was not recognized")
	}
	c = change("scan.register", id, map[string]any{"scanId": report.ID, "candidateIds": []string{candidate.ID}})
	receipt, err := s.Execute(ctx, c)
	if err != nil {
		t.Fatal(err)
	}
	replay, err := s.Execute(ctx, c)
	if err != nil || receipt.WorkspaceID != replay.WorkspaceID {
		t.Fatal("registration replay failed")
	}
	view, _ = s.Load(ctx)
	w, local = view.Snapshot.Find(id)
	if len(w.Categories) != 1 || len(w.Repositories) != 1 || len(local.Bindings) != 2 {
		t.Fatal("repeated discovery created duplicates")
	}
	after, _ := os.ReadFile(filepath.Join(repo, ".git", "config"))
	content, _ := os.ReadFile(marker)
	if string(before) != string(after) || string(content) != "unchanged" {
		t.Fatal("discovery/registration changed project content")
	}
}

func TestRegistrationRejectsChangedSourcesPolicyAndState(t *testing.T) {
	for _, mutation := range []string{"directory", "git-config", "ignore", "settings", "link"} {
		t.Run(mutation, func(t *testing.T) {
			if mutation == "link" && runtime.GOOS == "windows" {
				t.Skip("symlink privileges are not assumed")
			}
			s, root, id := registeredFixture(t)
			ctx := context.Background()
			repo := filepath.Join(root, "group", "repo")
			initRepository(t, repo)
			report, err := s.Scan(ctx, id, discovery.Options{})
			if err != nil {
				t.Fatal(err)
			}
			candidate := selected(t, report, "group/repo")
			plan, err := s.Prepare(ctx, change("scan.register", id, map[string]any{"scanId": report.ID, "candidateIds": []string{candidate.ID}}), true)
			if err != nil {
				t.Fatal(err)
			}
			switch mutation {
			case "directory":
				_ = os.Rename(repo, repo+"-old")
				initRepository(t, repo)
			case "git-config":
				f, err := os.OpenFile(filepath.Join(repo, ".git", "config"), os.O_APPEND|os.O_WRONLY, 0600)
				if err != nil {
					t.Fatal(err)
				}
				_, _ = f.WriteString("\n[remote \"origin\"]\n url = https://github.com/example/changed.git\n")
				_ = f.Close()
			case "ignore":
				_ = os.WriteFile(filepath.Join(root, ".warigariignore"), []byte("group/\n"), 0600)
			case "settings":
				_, err = s.Execute(ctx, change("workspace.create", "", map[string]any{"name": "Other", "root": t.TempDir()}))
				if err != nil {
					t.Fatal(err)
				}
			case "link":
				_ = os.Rename(filepath.Join(root, "group"), filepath.Join(root, "group-old"))
				_ = os.Symlink(filepath.Join(root, "group-old"), filepath.Join(root, "group"))
			}
			_, err = s.Apply(ctx, plan.Plan.ID, domain.ID("req"), domain.Hash(plan.Plan.ID))
			requireCode(t, err, "PLAN_STALE")
			view, _ := s.Load(ctx)
			w, _ := view.Snapshot.Find(id)
			if len(w.Repositories) != 0 {
				t.Fatal("stale selection committed")
			}
		})
	}
}

func TestRegistrationPreservesUnknownSavedScan(t *testing.T) {
	s, root, id := registeredFixture(t)
	_ = os.Mkdir(filepath.Join(root, "empty"), 0700)
	ctx := context.Background()
	report, err := s.Scan(ctx, id, discovery.Options{})
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(s.Directory, "scans", report.ID+".json")
	raw, _ := os.ReadFile(file)
	future := append([]byte(`{"future":true,`), raw[1:]...)
	_ = os.WriteFile(file, future, 0600)
	_, err = s.Execute(ctx, change("scan.register", id, map[string]any{"scanId": report.ID, "candidateIds": []string{report.Candidates[0].ID}}))
	requireCode(t, err, "UNKNOWN_FIELD")
	actual, _ := os.ReadFile(file)
	if string(actual) != string(future) {
		t.Fatal("unknown scan was changed")
	}
}

func TestRegistrationDoesNotReplaceAnExistingRemoteIdentity(t *testing.T) {
	s, root, id := registeredFixture(t)
	ctx := context.Background()
	repo := filepath.Join(root, "repo")
	initRepository(t, repo)
	configuration := filepath.Join(repo, ".git", "config")
	write := func(name string) {
		t.Helper()
		data := "[core]\n repositoryformatversion = 0\n bare = false\n[remote \"origin\"]\n url = https://github.com/example/" + name + ".git\n"
		if err := os.WriteFile(configuration, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("first")
	report, err := s.Scan(ctx, id, discovery.Options{})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Execute(ctx, change("scan.register", id, map[string]any{"scanId": report.ID, "candidateIds": []string{selected(t, report, "repo").ID}}))
	if err != nil {
		t.Fatal(err)
	}
	write("second")
	report, err = s.Scan(ctx, id, discovery.Options{})
	if err != nil {
		t.Fatal(err)
	}
	candidate := selected(t, report, "repo")
	if candidate.Registerable {
		t.Fatal("changed remote silently adopted")
	}
	_, err = s.Prepare(ctx, change("scan.register", id, map[string]any{"scanId": report.ID, "candidateIds": []string{candidate.ID}}), true)
	requireCode(t, err, "USER_SELECTION_REQUIRED")
	view, _ := s.Load(ctx)
	w, _ := view.Snapshot.Find(id)
	if w.Repositories[0].GitHub.Name != "first" {
		t.Fatal("catalog remote changed without reconciliation")
	}
}

func TestScanRegistrationRequiresEligibleAncestors(t *testing.T) {
	s, root, workspace := registeredFixture(t)
	const blocked = "Cafe\u0301"
	for _, name := range []string{blocked + "/group/project", "other/group/project"} {
		if err := os.MkdirAll(filepath.Join(root, filepath.FromSlash(name)), 0700); err != nil {
			t.Fatal(err)
		}
	}
	report, err := s.Scan(t.Context(), workspace, discovery.Options{})
	if err != nil {
		t.Fatal(err)
	}
	parent := selected(t, report, blocked)
	if parent.Registerable || len(parent.Diagnostics) == 0 || parent.Diagnostics[0].Code != "PATH_INVALID" {
		t.Fatalf("expected nonportable parent: %+v", parent)
	}
	for _, name := range []string{blocked + "/group", blocked + "/group/project", "other/group/project"} {
		candidate := selected(t, report, name)
		_, err := s.Prepare(t.Context(), change("scan.register", workspace, map[string]any{"scanId": report.ID, "candidateIds": []string{candidate.ID}}), false)
		if strings.HasPrefix(name, blocked+"/") {
			requireCode(t, err, "USER_SELECTION_REQUIRED")
			if candidate.Registerable || len(candidate.Diagnostics) == 0 {
				t.Errorf("%s offered despite blocked ancestor", name)
			}
		} else if !candidate.Registerable || err != nil {
			t.Fatalf("unrelated path blocked: %+v, %v", candidate, err)
		}
	}
}
