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

const GitHubListLimit = 100

func (c *Client) ListAccessible(ctx context.Context) ([]RemoteRepository, error) {
	const fields = `map({
		nameWithOwner: .full_name,
		isPrivate: .private,
		viewerPermission: (if .permissions.admin then "ADMIN"
			elif .permissions.maintain then "MAINTAIN" elif .permissions.push then "WRITE"
			elif .permissions.triage then "TRIAGE" else "READ" end)
	})`
	raw, err := c.Run(ctx, "gh", "", "api", "--method", "GET", "user/repos",
		"-f", "visibility=private", "-f", "sort=updated", "-F", "per_page="+strconv.Itoa(GitHubListLimit), "--jq", fields)
	if err != nil {
		return nil, err
	}
	return privateRepositories(raw)
}

func (c *Client) List(ctx context.Context, owner string) ([]RemoteRepository, error) {
	if !LoginName.MatchString(owner) {
		return nil, domain.Fail("INVALID_ARGUMENT", "Use a GitHub owner login.")
	}
	raw, e := c.Run(ctx, "gh", "", "repo", "list", owner, "--visibility", "private", "--limit", strconv.Itoa(GitHubListLimit), "--json", "nameWithOwner,isPrivate,viewerPermission")
	if e != nil {
		return nil, e
	}
	return privateRepositories(raw)
}

func privateRepositories(raw []byte) ([]RemoteRepository, error) {
	var result []RemoteRepository
	if json.Unmarshal(raw, &result) != nil {
		return nil, domain.Fail("GIT_FAILED", "GitHub repository listing could not be parsed.")
	}
	if len(result) > GitHubListLimit {
		return nil, domain.Fail("GIT_FAILED", "GitHub returned more repositories than requested.")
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

func (c *Client) ListBranches(ctx context.Context, repository domain.GitHub) ([]string, error) {
	if _, err := c.PrivateRepository(ctx, repository); err != nil {
		return nil, err
	}
	endpoint := "repos/" + repository.Owner + "/" + repository.Name + "/branches"
	raw, err := c.Run(ctx, "gh", "", "api", "--method", "GET", endpoint,
		"-F", "per_page="+strconv.Itoa(GitHubListLimit), "--jq", "map(.name)")
	if err != nil {
		return nil, err
	}
	branches := []string{}
	if json.Unmarshal(raw, &branches) != nil || branches == nil || len(branches) > GitHubListLimit {
		return nil, domain.Fail("GIT_FAILED", "GitHub branch listing could not be parsed.")
	}
	return branches, nil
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

// ApplyPublicationMetadata updates the reviewed About fields before the first push.
func (c *Client) ApplyPublicationMetadata(ctx context.Context, repository domain.GitHub, metadata domain.PublicationMetadata) error {
	if _, err := c.PrivateRepository(ctx, repository); err != nil {
		return err
	}
	_, err := c.Run(ctx, "gh", "", "repo", "edit", repository.Host+"/"+repository.Owner+"/"+repository.Name,
		"--description="+metadata.Description, "--homepage="+metadata.Homepage, "--add-topic="+strings.Join(metadata.Topics, ","))
	return err
}
