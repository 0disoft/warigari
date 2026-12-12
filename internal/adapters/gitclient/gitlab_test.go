package gitclient

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"warigari/internal/domain"
)

func TestGitLabBrowserReadsOnlyTheSelectedAccountAndPage(t *testing.T) {
	var calls []string
	account := "developer"
	client := &Client{Run: func(_ context.Context, tool, dir string, args ...string) ([]byte, error) {
		if tool != "glab" || strings.Join(args[:5], " ") != "api --hostname gitlab.com --method GET" {
			t.Fatalf("wrong API route: %s %v", tool, args)
		}
		endpoint := args[5]
		calls = append(calls, endpoint)
		switch {
		case endpoint == "user":
			return []byte(fmt.Sprintf(`{"username":%q,"email":"unused@example.invalid"}`, account)), nil
		case strings.HasPrefix(endpoint, "projects?"):
			q, _ := url.ParseQuery(strings.SplitN(endpoint, "?", 2)[1])
			if q.Get("membership") != "true" || q.Get("page") != "2" || q.Get("per_page") != "20" || q.Get("search") != "a + b" {
				t.Fatalf("wrong configured project page: %v", q)
			}
			return []byte(`[{"path_with_namespace":"Tools/Subgroup/Private","visibility":"private","ssh_url_to_repo":"ignored"}]`), nil
		case strings.HasPrefix(endpoint, "projects/tools%2Fsubgroup%2Fprivate/repository/branches?"):
			return []byte(`[{"name":"main","default":true},{"name":"feature/기능","default":false}]`), nil
		default:
			t.Fatalf("unexpected endpoint %q", endpoint)
			return nil, nil
		}
	}}
	projects, err := client.GitLabProjects(t.Context(), account, "a + b", 2)
	if err != nil || projects.Page != 2 || projects.HasNext || len(projects.Projects) != 1 ||
		projects.Projects[0] != (GitLabProjectRow{"tools/subgroup/private", true}) {
		t.Fatalf("project page: %+v %v", projects, err)
	}
	branches, err := client.GitLabBranches(t.Context(), account, projects.Projects[0].Project, "", 1)
	if err != nil || len(branches.Branches) != 2 || !branches.Branches[0].Default || branches.Branches[1].Name != "feature/기능" {
		t.Fatalf("branch page: %+v %v", branches, err)
	}
	account = "other"
	_, err = client.GitLabProjects(t.Context(), "developer", "", 1)
	if fault, ok := err.(*domain.Fault); !ok || fault.Code != "ACCOUNT_CHANGED" || len(calls) != 7 || calls[6] != "user" {
		t.Fatalf("account mismatch reached the project endpoint or returned the wrong error: %v %v", calls, err)
	}
}

func TestGitLabBrowserDiscardsPagesWhenTheAccountChanges(t *testing.T) {
	calls := 0
	client := &Client{Run: func(_ context.Context, _, _ string, args ...string) ([]byte, error) {
		calls++
		switch calls {
		case 1:
			return []byte(`{"username":"developer"}`), nil
		case 2:
			return []byte(`[{"path_with_namespace":"tools/private","visibility":"private"}]`), nil
		default:
			return []byte(`{"username":"another"}`), nil
		}
	}}
	data, err := client.GitLabProjects(t.Context(), "developer", "", 1)
	if f, ok := err.(*domain.Fault); !ok || f.Code != "ACCOUNT_CHANGED" || len(data.Projects) != 0 {
		t.Fatalf("an unconfirmed account published a page: %+v %v", data, err)
	}
	client.Run = func(context.Context, string, string, ...string) ([]byte, error) {
		return nil, domain.Fail("DEPENDENCY_MISSING", "GitLab CLI is not installed.")
	}
	_, err = client.GitLabAccount(t.Context())
	if f, ok := err.(*domain.Fault); !ok || f.Code != "DEPENDENCY_MISSING" {
		t.Fatalf("missing tool was not surfaced: %v", err)
	}
}
