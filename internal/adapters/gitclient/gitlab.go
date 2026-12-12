package gitclient

import (
	"context"
	"encoding/json"
	"net/url"
	"regexp"
	"strconv"
	"strings"

	"warigari/internal/adapters/gitremote"
	"warigari/internal/domain"
)

const GitLabPageSize = 20
const GitLabLastPage = 1000

var GitLabLogin = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,254}$`)

type GitLabProjectRow struct {
	Project string `json:"project"`
	Private bool   `json:"private"`
}

type GitLabBranchRow struct {
	Name    string `json:"name"`
	Default bool   `json:"default"`
}

type GitLabProjectPage struct {
	Account  string             `json:"account"`
	Page     int                `json:"page"`
	HasNext  bool               `json:"hasNext"`
	Projects []GitLabProjectRow `json:"projects"`
}

type GitLabBranchPage struct {
	Account  string            `json:"account"`
	Project  string            `json:"project"`
	Page     int               `json:"page"`
	HasNext  bool              `json:"hasNext"`
	Branches []GitLabBranchRow `json:"branches"`
}

func (c *Client) GitLabAccount(ctx context.Context) (string, error) {
	raw, err := c.Run(ctx, "glab", "", "api", "--hostname", "gitlab.com", "--method", "GET", "user")
	if err != nil {
		return "", err
	}
	var user struct {
		Username string `json:"username"`
	}
	if json.Unmarshal(raw, &user) != nil || !GitLabLogin.MatchString(user.Username) {
		return "", domain.Fail("AUTH_REQUIRED", "Sign in to GitLab.com in glab to browse projects.")
	}
	return user.Username, nil
}

func (c *Client) GitLabProjects(ctx context.Context, account, search string, page int) (GitLabProjectPage, error) {
	result := GitLabProjectPage{Account: account, Page: page, Projects: []GitLabProjectRow{}}
	query := url.Values{"membership": {"true"}, "simple": {"true"}, "order_by": {"id"}, "sort": {"asc"}}
	var rows []struct {
		Path       string `json:"path_with_namespace"`
		Visibility string `json:"visibility"`
	}
	if err := c.gitLabPage(ctx, account, "projects", search, page, query, &rows); err != nil {
		return result, err
	}
	if len(rows) > GitLabPageSize {
		return result, domain.Fail("GIT_FAILED", "GitLab CLI exceeded the requested page size.")
	}
	result.HasNext = len(rows) == GitLabPageSize && page < GitLabLastPage
	for _, row := range rows {
		project := strings.ToLower(row.Path)
		if gitremote.GitLabProject(project) {
			result.Projects = append(result.Projects, GitLabProjectRow{Project: project, Private: row.Visibility == "private"})
		}
	}
	return result, nil
}

func (c *Client) GitLabBranches(ctx context.Context, account, project, search string, page int) (GitLabBranchPage, error) {
	project = strings.ToLower(project)
	result := GitLabBranchPage{Account: account, Project: project, Page: page, Branches: []GitLabBranchRow{}}
	if !gitremote.GitLabProject(project) {
		return result, domain.Fail("INVALID_ARGUMENT", "Use a GitLab.com namespace/project path.")
	}
	endpoint := "projects/" + url.PathEscape(project) + "/repository/branches"
	var rows []GitLabBranchRow
	if err := c.gitLabPage(ctx, account, endpoint, search, page, url.Values{}, &rows); err != nil {
		return result, err
	}
	if len(rows) > GitLabPageSize {
		return result, domain.Fail("GIT_FAILED", "GitLab CLI exceeded the requested page size.")
	}
	result.HasNext = len(rows) == GitLabPageSize && page < GitLabLastPage
	for _, row := range rows {
		if ValidBranchName(row.Name) {
			result.Branches = append(result.Branches, row)
		}
	}
	return result, nil
}

func (c *Client) gitLabPage(ctx context.Context, account, endpoint, search string, page int, query url.Values, output any) error {
	if !GitLabLogin.MatchString(account) || page < 1 || page > GitLabLastPage || len(search) > 512 {
		return domain.Fail("INVALID_ARGUMENT", "Select a GitLab account and a valid page or search.")
	}
	matchAccount := func() error {
		selected, err := c.GitLabAccount(ctx)
		if err != nil {
			return err
		}
		if !strings.EqualFold(selected, account) {
			return domain.Fail("ACCOUNT_CHANGED", "GitLab CLI is using a different account. Confirm the current account before browsing.")
		}
		return nil
	}
	if err := matchAccount(); err != nil {
		return err
	}
	query.Set("page", strconv.Itoa(page))
	query.Set("per_page", strconv.Itoa(GitLabPageSize))
	if search := strings.TrimSpace(search); search != "" {
		query.Set("search", search)
	}
	raw, err := c.Run(ctx, "glab", "", "api", "--hostname", "gitlab.com", "--method", "GET", endpoint+"?"+query.Encode())
	if err != nil {
		return err
	}
	if err := matchAccount(); err != nil {
		return err
	}
	if err := json.Unmarshal(raw, output); err != nil || !strings.HasPrefix(strings.TrimSpace(string(raw)), "[") {
		return domain.Fail("GIT_FAILED", "GitLab CLI returned an invalid listing.")
	}
	return nil
}
