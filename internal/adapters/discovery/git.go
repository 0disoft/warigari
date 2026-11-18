package discovery

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"warigari/internal/domain"
)

type boundedBuffer struct {
	mu       sync.Mutex
	data     []byte
	overflow bool
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	n := len(p)
	left := 65536 - len(b.data)
	if len(p) > left {
		b.overflow = true
		p = p[:left]
	}
	b.data = append(b.data, p...)
	return n, nil
}

// Config parsing uses only the supplied bytes. Includes, hooks, transport,
// credential helpers and global configuration are never executed for discovery.
func configValues(ctx context.Context, data []byte) (map[string][]string, error) {
	executable, err := exec.LookPath("git")
	if err != nil {
		return nil, domain.Fail("DEPENDENCY_MISSING", "Git is required to inspect repository configuration.")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, "config", "--null", "--no-includes", "--file", "-", "--get-regexp", `^(remote\..*\.url|include.*\.path|core\.(bare|worktree)|extensions\..*)$`)
	for _, entry := range os.Environ() {
		key := strings.ToUpper(strings.SplitN(entry, "=", 2)[0])
		if !strings.HasPrefix(key, "GIT_") && key != "LC_ALL" {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "LC_ALL=C")
	cmd.Stdin = bytes.NewReader(data)
	output := &boundedBuffer{}
	cmd.Stdout = output
	cmd.Stderr = io.Discard
	cmd.WaitDelay = 200 * time.Millisecond
	err = cmd.Run()
	var exit *exec.ExitError
	if err != nil && !(errors.As(err, &exit) && exit.ExitCode() == 1) {
		return nil, domain.Fail("GIT_FAILED", "Git configuration could not be inspected within its limits.")
	}
	if output.overflow {
		return nil, domain.Fail("GIT_FAILED", "Git configuration output exceeded its limit.")
	}
	values := map[string][]string{}
	for _, record := range strings.Split(string(output.data), "\x00") {
		if record == "" {
			continue
		}
		key, value, ok := strings.Cut(record, "\n")
		if !ok {
			return nil, domain.Fail("GIT_FAILED", "Git configuration output is malformed.")
		}
		values[key] = append(values[key], value)
	}
	return values, nil
}

var ownerName = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,37}[A-Za-z0-9])?$`)
var repositoryName = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,100}$`)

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

func Observe(ctx context.Context, root *os.Root, relative string) (Candidate, error) {
	c := Candidate{Path: relative, Kind: "category", Structure: "ordinary", Registerable: true, Diagnostics: []Diagnostic{}}
	if err := NoLinks(root, relative, true); err != nil {
		return c, err
	}
	identity, err := Identity(filepath.Join(root.Name(), filepath.FromSlash(relative)))
	if err != nil {
		return c, err
	}
	c.DirectoryIdentity = domain.Digest([]byte(identity))
	metadata := []string{identity}
	diagnostic := func(code, message string) {
		c.Registerable = false
		c.Diagnostics = append(c.Diagnostics, Diagnostic{relative, code, message})
	}
	admin := path.Join(relative, ".git")
	info, gitErr := root.Lstat(filepath.FromSlash(admin))
	bare := false
	if errors.Is(gitErr, os.ErrNotExist) {
		// A bare repository has no .git entry. Only inspect these exact markers.
		_, headErr := root.Lstat(filepath.FromSlash(path.Join(relative, "HEAD")))
		_, oErr := root.Lstat(filepath.FromSlash(path.Join(relative, "objects")))
		_, rErr := root.Lstat(filepath.FromSlash(path.Join(relative, "refs")))
		bare = headErr == nil && oErr == nil && rErr == nil
		if !bare {
			c.Evidence = domain.Hash(metadata)
			return c, nil
		}
		admin = relative
	} else if gitErr != nil {
		return c, gitErr
	}
	c.Kind = "repository"
	c.Structure = "invalid-git"
	if !bare && (info.Mode()&os.ModeSymlink != 0) {
		diagnostic("GIT_STRUCTURE_UNSUPPORTED", "Linked Git metadata is not traversed.")
		c.Evidence = domain.Hash(metadata)
		return c, nil
	}
	if !bare && !info.IsDir() {
		data, err := ReadFile(root, admin, 65536)
		if err != nil {
			diagnostic("IO_FAILED", "The Git metadata entry is unreadable.")
		} else {
			metadata = append(metadata, domain.Digest(data))
			text := strings.ReplaceAll(string(data), "\\", "/")
			if strings.HasPrefix(text, "gitdir: ") {
				c.Structure = "separate-git-dir"
				if strings.Contains(text, "/worktrees/") {
					c.Structure = "linked-worktree"
				}
				if strings.Contains(text, "/modules/") {
					c.Structure = "submodule"
				}
				diagnostic("GIT_STRUCTURE_UNSUPPORTED", "External Git metadata is discoverable but cannot be automatically registered or relocated.")
			} else {
				diagnostic("GIT_FAILED", "The .git entry is not recognized Git metadata.")
			}
		}
		c.Evidence = domain.Hash(metadata)
		return c, nil
	}
	adminIdentity, err := Identity(filepath.Join(root.Name(), filepath.FromSlash(admin)))
	if err != nil {
		return c, err
	}
	metadata = append(metadata, adminIdentity)
	for _, name := range []string{"objects", "refs"} {
		if err := NoLinks(root, path.Join(admin, name), true); err != nil {
			diagnostic("GIT_FAILED", "Git administrative directories are missing, linked, or unreadable.")
		}
	}
	head, headErr := ReadFile(root, path.Join(admin, "HEAD"), 65536)
	configuration, configErr := ReadFile(root, path.Join(admin, "config"), 65536)
	if headErr != nil || configErr != nil {
		diagnostic("IO_FAILED", "Git HEAD or configuration is unreadable.")
		c.Evidence = domain.Hash(metadata)
		return c, nil
	}
	metadata = append(metadata, domain.Digest(head), domain.Digest(configuration))
	c.Evidence = domain.Hash(metadata)
	if !strings.HasPrefix(string(head), "ref: refs/") && !regexp.MustCompile(`^[0-9a-fA-F]{40}(?:[0-9a-fA-F]{24})?\s*$`).Match(head) {
		diagnostic("GIT_FAILED", "Git HEAD is malformed.")
		return c, nil
	}
	values, err := configValues(ctx, configuration)
	if err != nil {
		if fault, ok := err.(*domain.Fault); ok {
			diagnostic(fault.Code, fault.Message)
		}
		return c, nil
	}
	if bare {
		c.Structure = "bare"
		diagnostic("GIT_STRUCTURE_UNSUPPORTED", "A bare repository is not a portable working-tree target.")
		return c, nil
	}
	for key, values := range values {
		if strings.HasPrefix(key, "include") || key == "core.worktree" || strings.HasPrefix(key, "extensions.") || (key == "core.bare" && len(values) > 0 && values[0] != "false") {
			c.Structure = "special-config"
			diagnostic("GIT_STRUCTURE_UNSUPPORTED", "Configuration includes, extensions, or custom working trees require explicit inspection.")
			return c, nil
		}
	}
	identities := map[string]*domain.GitHub{}
	unsupported := false
	remoteCount := 0
	for key, urls := range values {
		if strings.HasPrefix(key, "remote.") && strings.HasSuffix(key, ".url") {
			for _, remote := range urls {
				remoteCount++
				identity := GitHubIdentity(remote)
				if identity == nil {
					unsupported = true
				} else {
					identities[strings.ToLower(identity.Owner+"/"+identity.Name)] = identity
				}
			}
		}
	}
	c.Structure = "local-only"
	if len(identities) == 1 && !unsupported {
		for _, identity := range identities {
			c.GitHub = identity
		}
		c.Structure = "github"
	}
	if len(identities) > 1 || (len(identities) > 0 && unsupported) {
		c.Structure = "ambiguous-remotes"
		diagnostic("BINDING_AMBIGUOUS", "Multiple remote identities require an explicit remote choice.")
	}
	if remoteCount > 0 && len(identities) == 0 {
		c.Structure = "unsupported-remote"
		c.Diagnostics = append(c.Diagnostics, Diagnostic{relative, "GIT_STRUCTURE_UNSUPPORTED", "No supported GitHub identity was found. Registration keeps this repository local-only."})
	}
	return c, nil
}
