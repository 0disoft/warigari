package storage

import (
	"bytes"
	"context"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"warigari/internal/adapters/fileops"
	"warigari/internal/domain"
)

type profileObjectPoolKey struct{}

type profileObjectSource struct {
	id, origin, upstream string
}

type profileObjectGroup struct {
	source      profileObjectSource
	pins        map[string]string
	remaining   int
	attempted   bool
	seed        string
	scope       string
	originURL   string
	upstreamURL string
}

type profileObjectPool struct {
	groups map[string]*profileObjectGroup
	active int
	window int
}

func newProfileObjectPool(rows []RestoreProfileRow) *profileObjectPool {
	return profileGroups(rows, false)
}
func profileGroups(rows []RestoreProfileRow, includeSingles bool) *profileObjectPool {
	pool := &profileObjectPool{groups: map[string]*profileObjectGroup{}}
	sources := map[profileObjectSource]*profileObjectGroup{}
	for _, row := range rows {
		if row.Action != "clone" {
			continue
		}
		source := profileObjectSource{id: row.SourceID, origin: row.Origin}
		if row.Role == "upstream" {
			source.upstream = row.Remote
		}
		group := sources[source]
		if group == nil {
			group = &profileObjectGroup{source: source, pins: map[string]string{}}
			sources[source] = group
		}
		group.pins[row.PlacementID] = row.Commit
		group.remaining++
	}
	for _, group := range sources {
		if group.remaining > 1 || includeSingles && len(sources) > 1 {
			for id := range group.pins {
				pool.groups[id] = group
			}
		}
	}
	if len(pool.groups) == 0 {
		return nil
	}
	return pool
}

func (p *profileObjectPool) release(group *profileObjectGroup) {
	if group.seed != "" {
		_ = os.RemoveAll(group.seed)
		group.seed = ""
		p.active--
	}
}

func (p *profileObjectPool) close() {
	for _, group := range p.groups {
		p.release(group)
	}
}

func (s *Store) sharedCloneScope(ctx context.Context, dir string, remotes ...string) string {
	raw, err := s.gitClient().Git(ctx, dir, "config", "--null", "--show-scope", "--list", "--includes")
	if err != nil {
		return ""
	}
	fields := bytes.Split(raw, []byte{0})
	if len(fields)%2 != 1 || len(fields[len(fields)-1]) != 0 {
		return ""
	}
	for i := 0; i+1 < len(fields); i += 2 {
		scope := string(fields[i])
		if scope != "system" && scope != "global" && scope != "command" {
			return ""
		}
		name, value, _ := strings.Cut(string(fields[i+1]), "\n")
		if !shareableGitSetting(name, value, remotes) {
			return ""
		}
	}
	return domain.Digest(raw)
}

func shareableGitSetting(name, value string, remotes []string) bool {
	section, rest, _ := strings.Cut(name, ".")
	switch section {
	case "includeif", "url", "remote":
		// Conditional includes and rewrites can select another identity or
		// endpoint after Git creates a repository at a different path.
		return false
	case "core":
		return rest != "worktree" && rest != "hookspath"
	case "credential", "http":
		if i := strings.LastIndexByte(rest, '.'); i >= 0 {
			scope, setting := rest[:i], rest[i+1:]
			scoped, err := url.Parse(scope)
			if err == nil && scoped.Hostname() != "" && !strings.Contains(scoped.Hostname(), "*") {
				relevant := slices.ContainsFunc(remotes, func(remote string) bool {
					target, _ := url.Parse(remote)
					return target != nil && strings.EqualFold(scoped.Hostname(), target.Hostname())
				})
				if !relevant {
					return true
				}
			}
			rest = setting
		}
		if section == "credential" {
			switch rest {
			case "username", "usehttppath":
				return true
			case "helper":
				// Shell helpers and helpers with arguments may use the
				// current directory or select a different local account.
				return slices.Contains([]string{"", "manager", "manager-core", "osxkeychain", "wincred", "libsecret", "cache", "store"}, value)
			}
			return false
		}
		return slices.Contains([]string{"sslbackend", "sslverify", "version", "followredirects", "useragent"}, rest)
	}
	return true
}

func (s *Store) seedProfileObjects(ctx context.Context, pool *profileObjectPool, group *profileObjectGroup, scope, origin, upstream string) {
	// Limit simultaneous scratch repositories when many sources are interleaved.
	if group.attempted || pool.active >= 4 {
		return
	}
	group.attempted = true
	dir, err := os.MkdirTemp("", "wrgr-objects-")
	if err != nil {
		return
	}
	group.seed = dir
	pool.active++
	ready := false
	defer func() {
		if !ready {
			pool.release(group)
		}
	}()
	if s.sharedCloneScope(ctx, dir, origin, upstream) != scope {
		return
	}
	git := s.gitClient().Git
	if _, err := git(ctx, dir, "clone", "--bare", "--no-hardlinks", "--no-local", "--no-recurse-submodules", "--template=", "--", origin, "."); err != nil {
		return
	}
	observed, err := git(ctx, dir, "config", "--local", "--get", "remote.origin.url")
	if err != nil || string(observed) != origin {
		return
	}
	if upstream != "" {
		pins := make([]string, 0, len(group.pins))
		for _, pin := range group.pins {
			pins = append(pins, pin)
		}
		slices.Sort(pins)
		args := append([]string{"fetch", "--no-tags", "--no-recurse-submodules", "--", upstream}, slices.Compact(pins)...)
		if _, err := git(ctx, dir, args...); err != nil {
			return
		}
	}
	group.scope, group.originURL, group.upstreamURL = scope, origin, upstream
	ready = true
}

// The pool is reachable only from the approved profile worker. That worker
// executes single-target Git plans sequentially, so a group has one caller.
func (s *Store) stageSharedProfileObjects(ctx context.Context, root *os.Root, stage, identity string, b GitBatch, t GitTarget, origin, upstream, revision string) (bool, error) {
	pool, _ := ctx.Value(profileObjectPoolKey{}).(*profileObjectPool)
	if pool == nil || len(b.Plan.Targets) != 1 || !strings.HasPrefix(origin, "https://") ||
		(upstream != "" && !strings.HasPrefix(upstream, "https://")) {
		return false, nil
	}
	group := pool.groups[t.Repository.ID]
	source := profileObjectSource{id: argString(b.Plan.Arguments, "expectedSourceId"),
		origin: argString(b.Plan.Arguments, "expectedRemote"), upstream: argString(b.Plan.Arguments, "expectedUpstream")}
	if group == nil || group.source != source || group.pins[t.Repository.ID] != revision || !restoreCommit.MatchString(revision) {
		return false, nil
	}
	defer func() {
		group.remaining--
		if group.remaining == 0 {
			pool.release(group)
		}
	}()
	directory := filepath.Join(root.Name(), filepath.FromSlash(stage))
	scope := s.sharedCloneScope(ctx, directory, origin, upstream)
	if scope == "" {
		return false, nil
	}
	seeded := group.seed != ""
	if !group.attempted && group.remaining == 1 {
		return false, nil
	}
	s.seedProfileObjects(ctx, pool, group, scope, origin, upstream)
	if !seeded && group.seed != "" {
		if traffic, ok := ctx.Value(profileTrafficKey{}).(*profileTraffic); ok {
			traffic.Prepared++
			traffic.PackBytes += measurePacks(filepath.Join(group.seed, "objects", "pack"))
		}
	}
	if group.seed == "" || group.scope != scope || group.originURL != origin || group.upstreamURL != upstream {
		return false, nil
	}
	if !seeded && s.sharedCloneScope(ctx, directory, origin, upstream) != scope {
		return false, nil
	}
	if _, err := s.resolveRestoreRevision(ctx, group.seed, revision); err != nil {
		return false, nil
	}
	return s.copyProfileObjects(ctx, root, stage, identity, group.seed, origin, revision)
}

func (s *Store) copyProfileObjects(ctx context.Context, root *os.Root, stage, identity, seed, origin, revision string) (bool, error) {
	candidate := stage + "/shared"
	name := filepath.FromSlash(candidate)
	if err := root.Mkdir(name, 0700); err != nil {
		return false, nil
	}
	candidateID, err := fileops.ID(root, candidate)
	if err != nil {
		return false, err
	}
	shared, err := s.installProfileObjects(ctx, root, stage, identity, candidate, seed, origin, revision)
	// An optional local clone may fail partway. Only remove the scratch
	// directory; leave the stage (and its journaled identity) in place.
	if currentID, err := fileops.ID(root, candidate); err != nil || currentID != candidateID {
		return false, domain.Fail("PLAN_STALE", "The shared clone scratch directory changed before cleanup.")
	}
	if cleanupErr := root.RemoveAll(name); cleanupErr != nil {
		return false, domain.Fail("IO_FAILED", "The shared clone scratch directory could not be removed.")
	}
	return shared, err
}

func (s *Store) installProfileObjects(ctx context.Context, root *os.Root, stage, identity, candidate, seed, origin, revision string) (bool, error) {
	dir := filepath.Join(root.Name(), filepath.FromSlash(candidate))
	git := s.gitClient().Git
	if _, err := git(ctx, dir, "clone", "--local", "--no-hardlinks", "--no-checkout", "--no-recurse-submodules", "--template=", "--origin", "origin", "--", seed, "."); err != nil {
		return false, nil
	}
	if _, err := git(ctx, dir, "remote", "set-url", "origin", origin); err != nil {
		return false, nil
	}
	observed, err := git(ctx, dir, "config", "--local", "--get", "remote.origin.url")
	if err != nil || string(observed) != origin {
		return false, nil
	}
	if _, err := s.resolveRestoreRevision(ctx, dir, revision); err != nil {
		return false, nil
	}
	if _, err := root.Lstat(filepath.FromSlash(candidate + "/.git/objects/info/alternates")); !errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	gitIdentity, err := fileops.ID(root, candidate+"/.git")
	if err != nil {
		return false, nil
	}
	source, err := root.OpenRoot(filepath.FromSlash(candidate))
	if err != nil {
		return false, nil
	}
	defer source.Close()
	target, err := root.OpenRoot(filepath.FromSlash(stage))
	if err != nil {
		return false, err
	}
	defer target.Close()
	if actual, err := fileops.ID(target, "."); err != nil || actual != identity {
		return false, domain.Fail("PLAN_STALE", "The clone stage changed before installing shared objects.")
	}
	if err := fileops.InstallGitDirectory(source, target, gitIdentity); err != nil {
		return false, err
	}
	return true, nil
}
