package discovery

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"warigari/internal/adapters/gitremote"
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
func configValues(ctx context.Context, executable string, data []byte) (map[string][]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	values, err := readConfigValues(ctx, executable, data, "--get-regexp", `^(remote\..*\.url|include.*\.path|core\.(bare|worktree)|extensions\..*)$`)
	if err != nil {
		return nil, err
	}
	// Git validates every boolean before the last value takes effect. Keep
	// the common literal case to one read and never coerce remote URLs.
	for _, value := range values["core.bare"] {
		if value == "false" || value == "true" {
			continue
		}
		typed, err := readConfigValues(ctx, executable, data, "--type=bool", "--get-regexp", `^core\.bare$`)
		if err != nil {
			return nil, err
		}
		if len(typed["core.bare"]) != len(values["core.bare"]) {
			return nil, domain.Fail("GIT_FAILED", "Git could not verify all core.bare settings.")
		}
		values["core.bare"] = typed["core.bare"]
		break
	}
	return values, nil
}

func readConfigValues(ctx context.Context, executable string, data []byte, query ...string) (map[string][]string, error) {
	args := append([]string{"config", "--null", "--no-includes", "--file", "-"}, query...)
	cmd := exec.CommandContext(ctx, executable, args...)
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
	err := cmd.Run()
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

func GitHubIdentity(remote string) *domain.GitHub {
	return gitremote.GitHubIdentity(remote)
}

func Observe(ctx context.Context, root *os.Root, relative string) (Candidate, error) {
	return observe(ctx, root, relative, nil, false)
}

// Observe rechecks rooted metadata while reusing parsed Git configuration when possible.
func (cache *GitConfigCache) Observe(ctx context.Context, root *os.Root, relative string) (Candidate, error) {
	return observe(ctx, root, relative, cache, false)
}

func observe(ctx context.Context, root *os.Root, relative string, cache *GitConfigCache, skipCategoryIdentity bool) (Candidate, error) {
	c := Candidate{Path: relative, Kind: "category", Structure: "ordinary", Registerable: true, Diagnostics: []Diagnostic{}}
	if err := NoLinks(root, relative, true); err != nil {
		return c, err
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
		if bare {
			admin = relative
		} else if skipCategoryIdentity {
			return c, nil
		}
	} else if gitErr != nil {
		return c, gitErr
	}
	identity, err := Identity(filepath.Join(root.Name(), filepath.FromSlash(relative)))
	if err != nil {
		return c, err
	}
	c.DirectoryIdentity = domain.Digest([]byte(identity))
	metadata := []string{identity}
	if errors.Is(gitErr, os.ErrNotExist) && !bare {
		c.Evidence = domain.Hash(metadata)
		return c, nil
	}
	diagnostic := func(code, message string) {
		c.Registerable = false
		c.Diagnostics = append(c.Diagnostics, Diagnostic{relative, code, message})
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
	configDigest := domain.Digest(configuration)
	metadata = append(metadata, domain.Digest(head), configDigest)
	c.Evidence = domain.Hash(metadata)
	if !strings.HasPrefix(string(head), "ref: refs/") && !regexp.MustCompile(`^[0-9a-fA-F]{40}(?:[0-9a-fA-F]{24})?\s*$`).Match(head) {
		diagnostic("GIT_FAILED", "Git HEAD is malformed.")
		return c, nil
	}
	config, err := cache.classify(ctx, configDigest, configuration)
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
	c.Structure, c.GitHub, c.GitLab = config.structure, config.github, config.gitlab
	if c.Registerable {
		c.GitHubRemotes = append([]GitHubRemote(nil), config.remotes...)
		c.GitLabRemotes = append([]GitLabRemote(nil), config.gitLabRemotes...)
	}
	if c.GitHub != nil {
		identity := *c.GitHub
		c.GitHub = &identity
	}
	if config.code != "" {
		c.Diagnostics = append(c.Diagnostics, Diagnostic{relative, config.code, config.message})
		c.Registerable = c.Registerable && !config.blocked
	}
	return c, nil
}
