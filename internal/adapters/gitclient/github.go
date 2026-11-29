package gitclient

import (
	"context"
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"warigari/internal/domain"
)

type Account struct {
	Login   string `json:"login"`
	Active  bool   `json:"active"`
	State   string `json:"state"`
	Storage string `json:"storage"`
}
type Accounts struct {
	Accounts []Account `json:"accounts"`
	Selected *string   `json:"selected"`
	Changed  bool      `json:"accountChanged"`
}

var LoginName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9-]{0,38}$`)
var RepoName = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}$`)

func (c *Client) Accounts(ctx context.Context) ([]Account, error) {
	raw, e := c.Run(ctx, "gh", "", "auth", "status", "--hostname", "github.com", "--json", "hosts")
	if e != nil {
		return nil, e
	}
	var response struct {
		Hosts map[string][]struct {
			Login       string `json:"login"`
			Active      bool   `json:"active"`
			State       string `json:"state"`
			TokenSource string `json:"tokenSource"`
		} `json:"hosts"`
	}
	if json.Unmarshal(raw, &response) != nil {
		return nil, domain.Fail("GIT_FAILED", "GitHub CLI returned an invalid authentication summary.")
	}
	result := []Account{}
	for _, a := range response.Hosts["github.com"] {
		if !LoginName.MatchString(a.Login) {
			continue
		}
		storage := "unknown"
		source := strings.ToLower(a.TokenSource)
		if strings.Contains(source, "keyring") {
			storage = "keyring"
		} else if strings.Contains(source, "environment") || strings.Contains(source, "token") && !strings.Contains(source, "oauth_token") {
			storage = "environment"
		} else if strings.Contains(source, "oauth_token") || strings.Contains(source, "hosts.yml") {
			storage = "file"
		}
		state := "invalid"
		if a.State == "success" {
			state = "authenticated"
		}
		result = append(result, Account{a.Login, a.Active, state, storage})
	}
	return result, nil
}
func (c *Client) Active(ctx context.Context, selected string) (Account, error) {
	accounts, e := c.Accounts(ctx)
	if e != nil {
		return Account{}, e
	}
	for _, a := range accounts {
		if a.Active && a.State == "authenticated" {
			if selected != "" && a.Login != selected {
				return a, domain.Fail("ACCOUNT_CHANGED", "GitHub CLI's active account differs from the explicitly selected account.")
			}
			return a, nil
		}
	}
	return Account{}, domain.Fail("AUTH_REQUIRED", "Sign in with gh auth login --hostname github.com --web, then explicitly select an account.")
}

type RemoteRepository struct {
	Name       string `json:"nameWithOwner"`
	Private    bool   `json:"isPrivate"`
	Permission string `json:"viewerPermission"`
}

func (c *Client) List(ctx context.Context, owner string) ([]RemoteRepository, error) {
	if !LoginName.MatchString(owner) {
		return nil, domain.Fail("INVALID_ARGUMENT", "Use a GitHub owner login.")
	}
	raw, e := c.Run(ctx, "gh", "", "repo", "list", owner, "--visibility", "private", "--limit", "100", "--json", "nameWithOwner,isPrivate,viewerPermission")
	if e != nil {
		return nil, e
	}
	var result []RemoteRepository
	if json.Unmarshal(raw, &result) != nil {
		return nil, domain.Fail("GIT_FAILED", "GitHub repository listing could not be parsed.")
	}
	if result == nil {
		result = []RemoteRepository{}
	}
	for _, r := range result {
		parts := strings.Split(r.Name, "/")
		if len(parts) != 2 || !LoginName.MatchString(parts[0]) || !RepoName.MatchString(parts[1]) || !r.Private {
			return nil, domain.Fail("SYNC_NOT_PRIVATE", "The private repository response did not match the requested boundary.")
		}
	}
	return result, nil
}

func (c *Client) ListArchived(ctx context.Context, owner string) ([]string, bool, error) {
	if !LoginName.MatchString(owner) {
		return nil, false, domain.Fail("INVALID_ARGUMENT", "Use a GitHub owner login.")
	}
	const limit = 1000
	raw, err := c.Run(ctx, "gh", "", "repo", "list", owner, "--archived", "--limit", strconv.Itoa(limit), "--json", "nameWithOwner,isArchived")
	if err != nil {
		return nil, false, err
	}
	var repositories []struct {
		Name     string `json:"nameWithOwner"`
		Archived bool   `json:"isArchived"`
	}
	if err := json.Unmarshal(raw, &repositories); err != nil || repositories == nil {
		return nil, false, domain.Fail("GIT_FAILED", "GitHub archive status could not be parsed.")
	}
	archived := make([]string, 0, len(repositories))
	for _, repository := range repositories {
		login, name, _ := strings.Cut(repository.Name, "/")
		if !repository.Archived || !strings.EqualFold(login, owner) || !RepoName.MatchString(name) {
			return nil, false, domain.Fail("GIT_FAILED", "GitHub returned an unexpected archived repository.")
		}
		archived = append(archived, strings.ToLower(name))
	}
	return archived, len(repositories) >= limit, nil
}

func (c *Client) Create(ctx context.Context, owner, name, active string) (RemoteRepository, error) {
	if !LoginName.MatchString(owner) || !RepoName.MatchString(name) || name == "." || name == ".." {
		return RemoteRepository{}, domain.Fail("INVALID_ARGUMENT", "Use a GitHub owner and repository name.")
	}
	// Creation is never used as an existence probe: confirm access separately first.
	endpoint := "user/repos"
	if owner != active {
		endpoint = "orgs/" + owner + "/repos"
	}
	raw, e := c.Run(ctx, "gh", "", "api", "--method", "POST", endpoint, "-f", "name="+name, "-F", "private=true")
	if e != nil {
		return RemoteRepository{}, e
	}
	var result struct {
		FullName string `json:"full_name"`
		Private  bool   `json:"private"`
	}
	if json.Unmarshal(raw, &result) != nil || !result.Private || !strings.EqualFold(result.FullName, owner+"/"+name) {
		return RemoteRepository{}, domain.Fail("SYNC_NOT_PRIVATE", "Creation could not be confirmed as the requested private repository. Inspect GitHub before retrying.")
	}
	return RemoteRepository{result.FullName, true, "ADMIN"}, nil
}
