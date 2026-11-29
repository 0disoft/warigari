package storage

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
	"warigari/internal/adapters/gitclient"
	"warigari/internal/domain"
)

type githubProfile struct {
	Format  string `json:"format"`
	Version int    `json:"schemaVersion"`
	Account string `json:"account"`
}

type RepositoryArchives struct {
	ArchivedIDs []string `json:"archivedIds"`
	Partial     bool     `json:"partial"`
}

func (s *Store) RepositoryArchives(ctx context.Context, workspaceID string) (RepositoryArchives, error) {
	result := RepositoryArchives{ArchivedIDs: []string{}}
	view, err := s.Load(ctx)
	if err != nil {
		return result, err
	}
	workspace, _ := view.Snapshot.Find(workspaceID)
	if workspace == nil {
		return result, domain.Fail("RESOURCE_NOT_FOUND", "The workspace was not found.")
	}
	owners := make(map[string]map[string][]string)
	for _, repo := range workspace.Repositories {
		if repo.GitHub == nil || !strings.EqualFold(repo.GitHub.Host, "github.com") {
			continue
		}
		owner, name := strings.ToLower(repo.GitHub.Owner), strings.ToLower(repo.GitHub.Name)
		if owners[owner] == nil {
			owners[owner] = make(map[string][]string)
		}
		owners[owner][name] = append(owners[owner][name], repo.ID)
	}
	if len(owners) == 0 {
		return result, nil
	}
	selected, err := s.selectedGitHub(ctx)
	if err != nil {
		return result, err
	}
	if selected == "" {
		return result, domain.Fail("USER_SELECTION_REQUIRED", "Select a GitHub account before checking archive status.")
	}
	queryContext, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	client := s.gitClient()
	if _, err := client.Active(queryContext, selected); err != nil {
		return result, err
	}
	for _, owner := range slices.Sorted(maps.Keys(owners)) {
		if queryContext.Err() != nil {
			result.Partial = true
			break
		}
		archived, truncated, err := client.ListArchived(queryContext, owner)
		if err != nil || truncated {
			result.Partial = true
		}
		for _, name := range archived {
			result.ArchivedIDs = append(result.ArchivedIDs, owners[owner][name]...)
		}
	}
	slices.Sort(result.ArchivedIDs)
	return result, nil
}

func (s *Store) selectedGitHub(ctx context.Context) (string, error) {
	account := ""
	e := s.locked(ctx, false, func(root *os.Root) error {
		if root == nil {
			return nil
		}
		raw, e := read(root, "github-profile.json")
		if errors.Is(e, os.ErrNotExist) {
			return nil
		}
		if e != nil {
			return e
		}
		if e = s.checkDocument("github-profile", raw); e != nil {
			return e
		}
		var profile githubProfile
		_ = json.Unmarshal(raw, &profile)
		account = profile.Account
		return nil
	})
	return account, e
}
func (s *Store) GitHub(ctx context.Context, command string, args map[string]any, execute bool, identifiers ...string) (any, error) {
	selected, e := s.selectedGitHub(ctx)
	if e != nil {
		return nil, e
	}
	client := s.gitClient()
	switch command {
	case "auth.login":
		return map[string]any{"loginCommand": "gh auth login --hostname github.com --web", "interactiveTerminalRequired": true}, nil
	case "auth.status":
		accounts, e := client.Accounts(ctx)
		if e != nil {
			return nil, e
		}
		changed := false
		var value *string
		if selected != "" {
			value = &selected
			for _, a := range accounts {
				if a.Active && a.Login != selected {
					changed = true
				}
			}
		}
		return gitclient.Accounts{Accounts: accounts, Selected: value, Changed: changed}, nil
	case "auth.select":
		account := argString(args, "account")
		if !gitclient.LoginName.MatchString(account) {
			return nil, domain.Fail("INVALID_ARGUMENT", "Select a valid GitHub login.")
		}
		if !execute {
			_, activeErr := client.Active(ctx, account)
			return map[string]any{"account": account, "willSwitchGitHubCLIAccount": activeErr != nil}, nil
		}
		if e = s.locked(ctx, false, func(root *os.Root) error { return s.guardOperations(root) }); e != nil {
			return nil, e
		}
		accounts, e := client.Accounts(ctx)
		if e != nil {
			return nil, e
		}
		index := slices.IndexFunc(accounts, func(a gitclient.Account) bool {
			return a.Login == account && a.State == "authenticated"
		})
		if index == -1 {
			return nil, domain.Fail("AUTH_REQUIRED", "Authenticate this account through gh before selecting it.")
		}
		if !accounts[index].Active {
			if _, e = client.Run(ctx, "gh", "", "auth", "switch", "--hostname", "github.com", "--user", account); e != nil {
				return nil, e
			}
		}
		if _, e = client.Active(ctx, account); e != nil {
			return nil, e
		}
		e = s.locked(ctx, true, func(root *os.Root) error {
			if e := s.guardOperations(root); e != nil {
				return e
			}
			raw, _ := domain.Encode(githubProfile{"warigari.github-profile", 1, account})
			return atomic(root, "github-profile.json", raw)
		})
		return map[string]any{"selected": account}, e
	}
	if selected == "" {
		return nil, domain.Fail("USER_SELECTION_REQUIRED", "Select a GitHub account explicitly with auth select first.")
	}
	active, e := client.Active(ctx, selected)
	if e != nil {
		return nil, e
	}
	owner, name := argString(args, "owner"), argString(args, "name")
	if command == "github.list" {
		var repositories []gitclient.RemoteRepository
		if all, _ := args["accessible"].(bool); all && owner == "" {
			repositories, e = client.ListAccessible(ctx)
		} else {
			if owner == "" {
				owner = active.Login
			}
			repositories, e = client.List(ctx, owner)
		}
		return map[string]any{"repositories": repositories, "limit": gitclient.GitHubListLimit, "mayHaveMore": len(repositories) == gitclient.GitHubListLimit}, e
	}
	if command == "github.branches" {
		repository := domain.GitHub{Host: "github.com", Owner: owner, Name: name}
		branches, e := client.ListBranches(ctx, repository)
		return map[string]any{"branches": branches, "limit": gitclient.GitHubListLimit, "mayHaveMore": len(branches) == gitclient.GitHubListLimit}, e
	}
	if owner == "" {
		owner = active.Login
	}
	if command == "github.create" {
		if !execute {
			return map[string]any{"owner": owner, "name": name, "visibility": "private", "account": selected}, nil
		}
		if len(identifiers) != 2 {
			return nil, domain.Fail("INVALID_ARGUMENT", "Remote creation requires request identity.")
		}
		return s.createGitHub(ctx, owner, name, active.Login, identifiers[0], identifiers[1])
	}
	return nil, domain.Fail("UNKNOWN_COMMAND", "Unknown GitHub operation.")
}

type githubWrite struct {
	Format     string                      `json:"format"`
	Version    int                         `json:"schemaVersion"`
	RequestID  string                      `json:"requestId"`
	Digest     string                      `json:"requestDigest"`
	Owner      string                      `json:"owner"`
	Name       string                      `json:"name"`
	Account    string                      `json:"account"`
	State      string                      `json:"state"`
	Repository *gitclient.RemoteRepository `json:"repository"`
}

func (s *Store) createGitHub(ctx context.Context, owner, name, account, request, digest string) (any, error) {
	intent := githubWrite{"warigari.github-write", 1, request, digest, owner, name, account, "pending", nil}
	existing := false
	e := s.locked(ctx, true, func(root *os.Root) error {
		if e := s.guardOperations(root); e != nil {
			return e
		}
		if !requestFile.MatchString(request + ".json") {
			return domain.Fail("INVALID_ARGUMENT", "A stable request ID is required for remote creation.")
		}
		raw, e := read(root, "github-writes/"+request+".json")
		if e == nil {
			if e = s.checkDocument("github-write", raw); e != nil {
				return e
			}
			var old githubWrite
			_ = json.Unmarshal(raw, &old)
			if old.Digest != digest || old.Owner != owner || old.Name != name || old.Account != account {
				return domain.Fail("REQUEST_ID_REUSED", "This creation request has another body or account.")
			}
			intent = old
			existing = true
			return nil
		}
		if !errors.Is(e, os.ErrNotExist) {
			return e
		}
		if e = directory(root, "github-writes"); e != nil {
			return e
		}
		raw, _ = domain.Encode(intent)
		return atomic(root, "github-writes/"+request+".json", raw)
	})
	if e != nil {
		return nil, e
	}
	if existing {
		if intent.State == "succeeded" {
			return intent.Repository, nil
		}
		return nil, domain.Fail("INTERRUPTED", "This creation request has an uncertain external outcome. Inspect the private repository on GitHub before choosing a new request; it was not replayed.")
	}
	repository, e := s.gitClient().Create(ctx, owner, name, account)
	if e != nil {
		return nil, e
	}
	intent.State = "succeeded"
	intent.Repository = &repository
	e = s.locked(context.Background(), true, func(root *os.Root) error {
		raw, _ := domain.Encode(intent)
		return atomic(root, "github-writes/"+request+".json", raw)
	})
	if e != nil {
		return nil, e
	}
	return repository, nil
}

var requestFile = regexp.MustCompile(`^req_[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}\.json$`)
