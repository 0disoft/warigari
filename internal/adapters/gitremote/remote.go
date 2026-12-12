package gitremote

import (
	"net/url"
	"regexp"
	"strings"
	"warigari/internal/domain"
)

var ownerName = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,37}[A-Za-z0-9])?$`)
var repositoryName = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}$`)
var remoteName = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,99}$`)

func Named(remote string) bool { return remoteName.MatchString(remote) }

func GitHubIdentity(remote string) *domain.GitHub {
	remote = strings.TrimSpace(remote)
	location := ""
	if strings.HasPrefix(strings.ToLower(remote), "git@github.com:") {
		location = remote[len("git@github.com:"):]
	} else {
		u, err := url.Parse(remote)
		if err != nil || !strings.EqualFold(u.Hostname(), "github.com") || u.RawQuery != "" || u.Fragment != "" || ((u.Scheme != "https" || u.Port() != "") && (u.Scheme != "ssh" || (u.Port() != "" && u.Port() != "22"))) {
			return nil
		}
		location = strings.TrimPrefix(u.Path, "/")
	}
	location = strings.TrimSuffix(location, ".git")
	parts := strings.Split(location, "/")
	if len(parts) != 2 || !ownerName.MatchString(parts[0]) || !repositoryName.MatchString(parts[1]) || parts[1] == "." || parts[1] == ".." {
		return nil
	}
	return &domain.GitHub{Host: "github.com", Owner: parts[0], Name: parts[1]}
}

var gitLabSegment = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,254}$`)

// GitLabProject accepts a GitLab.com namespace and project, including subgroups.
func GitLabProject(project string) bool {
	parts := strings.Split(project, "/")
	if len(project) > 1024 || len(parts) < 2 || len(parts) > 21 {
		return false
	}
	for _, part := range parts {
		if !gitLabSegment.MatchString(part) || strings.HasSuffix(part, ".") || strings.Contains(part, "..") {
			return false
		}
	}
	return !strings.HasSuffix(strings.ToLower(parts[len(parts)-1]), ".git")
}

// GitLabIdentity extracts only a credential-free, canonical project identity.
func GitLabIdentity(remote string) string {
	remote = strings.TrimSpace(remote)
	location := ""
	if strings.HasPrefix(strings.ToLower(remote), "git@gitlab.com:") {
		location = remote[len("git@gitlab.com:"):]
	} else {
		u, err := url.Parse(remote)
		if err != nil || !strings.EqualFold(u.Hostname(), "gitlab.com") || u.RawQuery != "" || u.ForceQuery ||
			u.Fragment != "" || u.RawPath != "" || u.Opaque != "" {
			return ""
		}
		switch u.Scheme {
		case "https":
			if u.User != nil || u.Port() != "" {
				return ""
			}
		case "ssh":
			if u.User == nil || u.User.Username() != "git" || (u.Port() != "" && u.Port() != "22") {
				return ""
			}
			if _, hasPassword := u.User.Password(); hasPassword {
				return ""
			}
		default:
			return ""
		}
		location = strings.TrimPrefix(u.Path, "/")
	}
	project := strings.TrimSuffix(location, ".git")
	if !GitLabProject(project) {
		return ""
	}
	return strings.ToLower(project)
}

// Project converts the two legacy identity fields to the shared source shape.
func Project(github *domain.GitHub, gitlab string) *domain.ProjectRemote {
	if github != nil {
		return &domain.ProjectRemote{Provider: "github", Project: github.Owner + "/" + github.Name}
	}
	if GitLabProject(gitlab) {
		return &domain.ProjectRemote{Provider: "gitlab", Project: strings.ToLower(gitlab)}
	}
	return nil
}

// ParseKey accepts a credential-free host/project key used in restore manifests.
func ParseKey(key string) *domain.ProjectRemote {
	host, project, ok := strings.Cut(key, "/")
	if !ok {
		return nil
	}
	switch host {
	case "github.com":
		owner, name, ok := strings.Cut(project, "/")
		if ok && ownerName.MatchString(owner) && repositoryName.MatchString(name) && name != "." && name != ".." {
			return &domain.ProjectRemote{Provider: "github", Project: project}
		}
		return nil
	case "gitlab.com":
		return Project(nil, project)
	default:
		return nil
	}
}

func ProjectKey(project *domain.ProjectRemote) string {
	if project == nil {
		return ""
	}
	return strings.ToLower(project.Provider + ".com/" + project.Project)
}

func ProjectURL(project *domain.ProjectRemote, transport string) string {
	if project == nil {
		return ""
	}
	host := project.Provider + ".com"
	if transport == "ssh" {
		return "git@" + host + ":" + project.Project + ".git"
	}
	return "https://" + host + "/" + project.Project + ".git"
}

func CloneURL(github *domain.GitHub, gitlab, transport string) string {
	return ProjectURL(Project(github, gitlab), transport)
}

func Key(github *domain.GitHub, gitlab string) string {
	return ProjectKey(Project(github, gitlab))
}
