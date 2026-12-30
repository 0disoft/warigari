// Package gitclient runs bounded system Git and GitHub CLI processes without shell interpolation.
package gitclient

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"warigari/internal/domain"
)

type RunFunc func(context.Context, string, string, ...string) ([]byte, error)
type Client struct{ Run RunFunc }

func New() *Client { return &Client{Run: Execute} }

type buffer struct {
	sync.Mutex
	limit    int
	data     []byte
	exceeded bool
}

func (b *buffer) Write(p []byte) (int, error) {
	b.Lock()
	defer b.Unlock()
	n := len(p)
	left := b.limit - len(b.data)
	if len(p) > left {
		b.exceeded = true
		p = p[:left]
	}
	b.data = append(b.data, p...)
	return n, nil
}

type localStatusContextKey struct{}

// LocalRead disables network protocols and lazy object downloads for inspection.
func LocalRead(ctx context.Context) context.Context {
	return context.WithValue(ctx, localStatusContextKey{}, true)
}

type offlineContextKey struct{}

// Offline permits local bundle transport without lazy fetches or global filters.
func Offline(ctx context.Context) context.Context {
	return context.WithValue(ctx, offlineContextKey{}, true)
}

func Execute(ctx context.Context, tool, directory string, args ...string) ([]byte, error) {
	executable, err := exec.LookPath(tool)
	if err != nil {
		return nil, domain.Fail("DEPENDENCY_MISSING", "Install the required Git, SSH, GitHub CLI, or GitLab CLI executable.")
	}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, executable, args...)
	cmd.Dir = directory
	for _, entry := range os.Environ() {
		key := strings.ToUpper(strings.SplitN(entry, "=", 2)[0])
		if strings.HasPrefix(key, "GIT_") || key == "GH_DEBUG" || key == "GH_HOST" || (tool == "glab" && (key == "DEBUG" || key == "GLAB_DEBUG")) || key == "LC_ALL" || key == "SSH_ASKPASS" {
			continue
		}
		cmd.Env = append(cmd.Env, entry)
	}
	cmd.Env = append(cmd.Env, "GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "GCM_INTERACTIVE=never", "GH_PROMPT_DISABLED=1", "GH_HOST=github.com", "LC_ALL=C", "GIT_SSH_COMMAND=ssh -oBatchMode=yes")
	const commandOutputLimit = 1 << 20
	outputLimit := commandOutputLimit
	// The catalog blob is a document. Keep all other output, including
	// diagnostics from this command, under the ordinary subprocess limit.
	if n := len(args); tool == "git" && n >= 3 && args[n-3] == "cat-file" && args[n-2] == "blob" {
		outputLimit = domain.MaxDocumentBytes
	}
	out, diagnostic := &buffer{limit: outputLimit}, &buffer{limit: commandOutputLimit}
	cmd.Stdout = out
	cmd.Stderr = diagnostic
	cmd.Stdin = nil
	if tool == "git" && ctx.Value(offlineContextKey{}) == true {
		cmd.Env = append(cmd.Env, "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=file", "GIT_NO_REPLACE_OBJECTS=1", "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_LFS_SKIP_SMUDGE=1")
	} else if tool == "git" && ctx.Value(localStatusContextKey{}) == true {
		cmd.Env = append(cmd.Env, "GIT_NO_LAZY_FETCH=1", "GIT_ALLOW_PROTOCOL=")
	}
	cmd.WaitDelay = 500 * time.Millisecond
	configure(cmd)
	err = cmd.Run()
	if ctx.Err() != nil {
		return nil, domain.Fail("CANCELLED", "The subprocess was cancelled or reached its two-minute limit. Its outcome may need inspection.")
	}
	if out.exceeded || diagnostic.exceeded {
		return nil, domain.Fail("GIT_FAILED", "Subprocess output exceeded the bounded limit; raw output was discarded.")
	}
	if err != nil {
		// A quiet revision lookup distinguishes an unresolved name from a Git failure.
		if n := len(args); tool == "git" && n >= 5 && slices.Equal(args[n-5:n-1], []string{"rev-parse", "--verify", "--quiet", "--end-of-options"}) &&
			cmd.ProcessState != nil && cmd.ProcessState.ExitCode() == 1 && len(diagnostic.data) == 0 {
			return nil, domain.Fail("RESOURCE_NOT_FOUND", "The requested revision was not found.")
		}
		message := strings.ToLower(string(diagnostic.data) + "\n" + string(out.data))
		if tool == "git" && runtime.GOOS == "windows" && strings.Contains(message, "'$git_dir' too big") {
			return nil, domain.Fail("PATH_INVALID", "Git for Windows could not open a repository at this depth. Choose a shorter workspace path.")
		}
		code := "GIT_FAILED"
		if tool == "git" && len(args) >= 5 && args[len(args)-5] == "ls-remote" && args[len(args)-4] == "--symref" {
			code = remoteReadFailure(message)
		} else if tool == "glab" && (strings.Contains(message, "401") || strings.Contains(message, "glab auth login") ||
			strings.Contains(message, "no access token") || strings.Contains(message, "not logged in")) {
			code = "AUTH_REQUIRED"
		} else if strings.Contains(message, "authentication") || strings.Contains(message, "publickey") || strings.Contains(message, "could not read username") || strings.Contains(message, "gh auth login") || strings.Contains(message, "bad credentials") {
			code = "AUTH_REQUIRED"
		} else if strings.Contains(message, "could not resolve") || strings.Contains(message, "unable to access") || strings.Contains(message, "connection timed out") {
			code = "NETWORK_FAILED"
		} else if strings.Contains(message, "non-fast-forward") || strings.Contains(message, "fetch first") {
			code = "GIT_DIVERGED"
		} else if tool == "gh" || tool == "glab" {
			code = "ACCESS_DENIED"
		}
		if tool == "glab" {
			return nil, domain.Fail(code, "GitLab CLI could not read GitLab.com. Inspect its authentication and the selected project access.")
		}
		return nil, domain.Fail(code, "The external command failed. Inspect Git/GitHub authentication and repository access; raw subprocess output was withheld.")
	}
	if len(out.data) > 0 && out.data[len(out.data)-1] == 0 {
		return out.data, nil
	}
	if tool == "git" {
		// Unicode whitespace can be part of a literal Git ref.
		return bytes.Trim(out.data, " \t\r\n\v\f"), nil
	}
	return bytes.TrimSpace(out.data), nil
}
func (c *Client) Git(ctx context.Context, directory string, args ...string) ([]byte, error) {
	// Inspect the working tree directly without a configured filesystem monitor.
	prefix := []string{"-c", "core.fsmonitor=false", "-c", "pull.rebase=false", "-c", "pull.ff=only", "-c", "pull.autostash=false", "-c", "merge.autostash=false", "-c", "rebase.autostash=false", "-c", "submodule.recurse=false", "-c", "fetch.recurseSubmodules=false", "-c", "push.followTags=false", "-c", "push.recurseSubmodules=no"}
	if runtime.GOOS == "windows" {
		// Allow long paths in repositories and their checked-out files.
		prefix = append(prefix, "-c", "core.longpaths=true")
	}
	return c.Run(ctx, "git", directory, append(prefix, args...)...)
}

type Status struct {
	APIVersion   int                `json:"apiVersion"`
	RepositoryID string             `json:"repositoryId"`
	Branch       *string            `json:"branch"`
	Upstream     *string            `json:"upstream"`
	State        string             `json:"state"`
	Incoming     *int               `json:"incoming"`
	Outgoing     *int               `json:"outgoing"`
	FetchedAt    *string            `json:"fetchedAt"`
	Error        *domain.Diagnostic `json:"error"`
	Dirty        bool               `json:"dirty"`
	Head         string             `json:"head"`
	ObservedAt   string             `json:"observedAt"`
	Remote       string             `json:"remote"`
	MergeRef     string             `json:"mergeRef"`
}

func Unknown(id string, err error) Status {
	var f *domain.Fault
	code, message := "GIT_FAILED", "Repository state could not be inspected."
	if errors.As(err, &f) {
		code, message = f.Code, f.Message
	}
	return Status{APIVersion: 1, RepositoryID: id, State: "unavailable", ObservedAt: time.Now().UTC().Format(time.RFC3339Nano), Error: &domain.Diagnostic{Code: code, Message: message}}
}

// Preserve completed observations and the cause of an interrupted probe.
func (st Status) probeFailure(err error, fallback *domain.Diagnostic) (Status, error) {
	st.Error = Unknown(st.RepositoryID, err).Error
	if fallback != nil && (err == nil || st.Error.Code == "GIT_FAILED") {
		st.Error = fallback
		err = domain.Fail(fallback.Code, fallback.Message)
	}
	if st.Incoming == nil || st.Outgoing == nil {
		st.State = "unavailable"
	}
	return st, err
}

func (c *Client) Status(ctx context.Context, directory, id string, fetchedAt *string) (Status, error) {
	// Status is a local observation even in repositories with partial objects.
	ctx = context.WithValue(ctx, localStatusContextKey{}, true)
	st := Status{APIVersion: 1, RepositoryID: id, State: "stale", FetchedAt: fetchedAt, ObservedAt: time.Now().UTC().Format(time.RFC3339Nano)}
	head, e := c.Git(ctx, directory, "rev-parse", "--verify", "HEAD")
	if e != nil {
		return Unknown(id, e), e
	}
	st.Head = string(head)
	dirty, e := c.Git(ctx, directory, "status", "--porcelain=v1", "-z", "--untracked-files=normal", "--ignore-submodules=none")
	if e != nil {
		return Unknown(id, e), e
	}
	st.Dirty = len(dirty) > 0
	ref, e := c.Git(ctx, directory, "symbolic-ref", "--quiet", "HEAD")
	branch, localBranch := strings.CutPrefix(string(ref), "refs/heads/")
	if e != nil || !localBranch {
		return st.probeFailure(e, &domain.Diagnostic{Code: "GIT_DETACHED_HEAD", Message: "HEAD is detached; select a branch outside Warigari."})
	}
	st.Branch = &branch
	upstream, e := c.Git(ctx, directory, "rev-parse", "--abbrev-ref", "--symbolic-full-name", "@{upstream}")
	if e != nil {
		return st.probeFailure(e, &domain.Diagnostic{Code: "GIT_UPSTREAM_MISSING", Message: "This branch has no available configured upstream."})
	}
	upstreamValue := string(upstream)
	st.Upstream = &upstreamValue
	counts, e := c.Git(ctx, directory, "rev-list", "--left-right", "--count", "HEAD...@{upstream}", "--")
	if e != nil {
		return Unknown(id, e), e
	}
	fields := strings.Fields(string(counts))
	if len(fields) != 2 {
		return Unknown(id, io.ErrUnexpectedEOF), io.ErrUnexpectedEOF
	}
	out, e := strconv.Atoi(fields[0])
	if e != nil {
		return Unknown(id, e), e
	}
	in, e := strconv.Atoi(fields[1])
	if e != nil {
		return Unknown(id, e), e
	}
	st.Incoming = &in
	st.Outgoing = &out
	remote, e := c.Git(ctx, directory, "config", "--get", "branch."+*st.Branch+".remote")
	if e != nil {
		return st.probeFailure(e, nil)
	}
	st.Remote = string(remote)
	if !regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]*$`).MatchString(st.Remote) {
		return Unknown(id, domain.Fail("GIT_UPSTREAM_MISSING", "The upstream must reference a named remote, not an arbitrary URL.")), domain.Fail("GIT_UPSTREAM_MISSING", "A named remote is required.")
	}
	// Git resolves @{upstream} from the first merge ref. A scalar
	// config --get would select the last value for a multi-merge branch.
	merges, e := c.Git(ctx, directory, "config", "--null", "--get-all", "branch."+*st.Branch+".merge")
	if e != nil {
		return st.probeFailure(e, nil)
	}
	merge, _, _ := bytes.Cut(merges, []byte{0})
	st.MergeRef = string(merge)
	return st.WithFetchTime(fetchedAt), nil
}

// WithFetchTime attaches fetch evidence to a successful local status observation.
func (st Status) WithFetchTime(fetchedAt *string) Status {
	st.FetchedAt = fetchedAt
	st.State = "stale"
	if fetchedAt != nil {
		when, e := time.Parse(time.RFC3339Nano, *fetchedAt)
		if age := time.Since(when); e == nil && age >= 0 && age < 5*time.Minute {
			st.State = "fresh"
		}
	}
	return st
}
func (c *Client) Work(ctx context.Context, directory, verb string, before Status) (Status, error) {
	return c.work(ctx, directory, verb, before, nil)
}

func (c *Client) WorkWithCheckoutRoute(ctx context.Context, directory, verb string, before Status, expected CheckoutRoute, remotes map[string]string, repository string) (Status, error) {
	return c.work(ctx, directory, verb, before, func(ctx context.Context, status Status) (*CheckoutRoute, error) {
		route, err := c.ReviewCheckoutRoute(ctx, directory, verb, status, remotes, repository)
		if err != nil {
			return nil, err
		}
		if route != expected {
			return nil, domain.Fail("PLAN_STALE", "The effective checkout route changed. Review a new plan.")
		}
		return &route, nil
	})
}

type reviewedTipsKey struct{}

// WithReviewedTips restricts a workspace pull to commits approved after Fetch.
func WithReviewedTips(ctx context.Context, tips map[string]string) context.Context {
	return context.WithValue(ctx, reviewedTipsKey{}, tips)
}

func (c *Client) work(ctx context.Context, directory, verb string, before Status, verify func(context.Context, Status) (*CheckoutRoute, error)) (Status, error) {
	if before.Branch == nil {
		return before, domain.Fail("GIT_DETACHED_HEAD", "A branch is required for this operation.")
	}
	if before.Upstream == nil || before.Remote == "" || before.Remote == "." || !strings.HasPrefix(before.MergeRef, "refs/heads/") {
		return before, domain.Fail("GIT_UPSTREAM_MISSING", "An ordinary configured remote branch is required.")
	}
	if verb == "pull" && before.Dirty {
		return before, domain.Fail("GIT_DIRTY", "Pull requires a clean worktree, including untracked files.")
	}
	if verify != nil {
		if _, err := verify(ctx, before); err != nil {
			return before, err
		}
	}
	fetch := []string{"fetch", "--no-recurse-submodules", "--no-tags", "--", before.Remote}
	tips, pinned := ctx.Value(reviewedTipsKey{}).(map[string]string)
	if pinned {
		fetch = append(fetch, before.MergeRef)
	} else {
		// A wildcard fetch can succeed even after the tracked branch is deleted.
		// Require its exact source in addition to the configured fetch refspecs.
		// This command-local entry has no destination and does not enable pruning.
		fetch = append([]string{"-c", "remote." + before.Remote + ".fetch=" + before.MergeRef}, fetch...)
	}
	if _, err := c.Git(ctx, directory, fetch...); err != nil {
		return before, err
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	current, err := c.Status(ctx, directory, before.RepositoryID, &now)
	if err != nil {
		return current, err
	}
	if current.Head != before.Head || current.Branch == nil || *current.Branch != *before.Branch || current.Upstream == nil || *current.Upstream != *before.Upstream || current.Remote != before.Remote || current.MergeRef != before.MergeRef {
		return current, domain.Fail("PLAN_STALE", "HEAD or upstream changed while fetching. Review a new plan.")
	}
	if verb == "fetch" {
		return current, nil
	}
	pushRemote, pushRef := current.Remote, current.MergeRef
	sameUpstream := true
	if verify != nil {
		route, err := verify(ctx, current)
		if err != nil {
			return current, err
		}
		if verb == "push" {
			pushRemote, pushRef = route.PushRemote, route.PushRef
			sameUpstream = route.PushRemote == route.ReadRemote && route.PushRepository == route.ReadRepository
		}
	}
	if sameUpstream && current.Incoming != nil && current.Outgoing != nil && *current.Incoming > 0 && *current.Outgoing > 0 {
		return current, domain.Fail("GIT_DIVERGED", "The branch has diverged from its upstream.")
	}
	if verb == "pull" {
		if current.Dirty {
			return current, domain.Fail("GIT_DIRTY", "Worktree changes appeared during fetch.")
		}
		remote, ref := current.Remote, current.MergeRef
		if pinned {
			tip, e := c.Git(ctx, directory, "rev-parse", "--verify", "@{upstream}^{commit}")
			if e != nil {
				return current, e
			}
			fetched, e := c.Git(ctx, directory, "rev-parse", "--verify", "FETCH_HEAD^{commit}")
			if e != nil {
				return current, e
			}
			if len(tip) == 0 || string(fetched) != string(tip) || string(tip) != tips[before.RepositoryID] || current.Incoming == nil || *current.Incoming == 0 || current.Outgoing == nil || *current.Outgoing != 0 {
				return current, domain.Fail("PLAN_STALE", "Upstream changed. Fetch and review again.")
			}
			// Fetch has just completed. Pull the immutable object locally so another
			// remote change cannot advance HEAD beyond the reviewed commit.
			remote, ref = ".", string(tip)
		}
		_, err = c.Git(ctx, directory, "pull", "--ff-only", "--no-rebase", "--no-autostash", "--no-recurse-submodules", "--", remote, ref)
	} else if verb == "push" {
		_, err = c.Git(ctx, directory, "push", "--porcelain", "--no-follow-tags", "--recurse-submodules=no", "--", pushRemote, current.Head+":"+pushRef)
	} else {
		err = domain.Fail("INVALID_ARGUMENT", "Unsupported Git operation.")
	}
	if err != nil {
		return current, err
	}
	observed, err := c.Status(ctx, directory, before.RepositoryID, &now)
	if err != nil {
		// Git has already confirmed the mutation. Only the follow-up status is unknown.
		observed = Unknown(before.RepositoryID, err)
		observed.FetchedAt = &now
	}
	return observed, nil
}
