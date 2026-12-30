package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"
	"sync"
	"time"
	"warigari/internal/domain"
)

const updateDir = "workspace-updates"
const updateIndexThreshold = 128

const updateIndexFile = "workspace-update-index.json"

type updateHint struct {
	ID   string `json:"planId"`
	Seal string `json:"seal"`
}
type updateHintDocument struct {
	Version int                   `json:"schemaVersion"`
	Hints   map[string]updateHint `json:"hints"`
}

// Cached IDs are hints only. Never repair an unreadable or future document
// by overwriting it. A verified in-memory index can still serve this process.
func loadUpdateHints(root *os.Root) (map[string]updateHint, bool) {
	raw, err := read(root, updateIndexFile)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]updateHint{}, true
	}
	if err != nil {
		return nil, false
	}
	var doc updateHintDocument
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if _, err = domain.Parse(raw); err != nil || decoder.Decode(&doc) != nil || doc.Version != 1 || doc.Hints == nil || len(doc.Hints) > 1024 {
		return nil, false
	}
	return doc.Hints, true
}

func saveUpdateHint(root *os.Root, ws string, hint updateHint) {
	hints, ok := loadUpdateHints(root)
	if !ok {
		return
	}
	if len(hints) >= 1024 {
		clear(hints)
	}
	hints[ws] = hint
	if raw, err := domain.Encode(updateHintDocument{1, hints}); err == nil {
		// Cache persistence is optional, including in a read-only store.
		_ = atomic(root, updateIndexFile, raw)
	}
}

type updateReadCache struct {
	mu      sync.Mutex
	hints   map[string]updateHint
	digest  string
	journal updateJournal
}

func (c *updateReadCache) invalidate() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.hints = nil
	c.digest = ""
	c.journal = updateJournal{}
}

// The directory lock is held through candidate selection and journal decoding.
// Do not trust directory mtime alone: editing a file need not touch its parent.
func (s *Store) savedUpdate(ctx context.Context, ws, id string, paged bool) (updateJournal, error) {
	var j updateJournal
	err := s.locked(ctx, false, func(root *os.Root) error {
		cache := &s.updates
		cache.mu.Lock()
		defer cache.mu.Unlock()
		var memo *updateReadCache
		if paged {
			memo = cache
		}
		var err error
		if id != "" {
			j, err = readUpdate(root, ws, id, memo)
			return err
		}
		if root == nil {
			return noUpdate()
		}
		if cache.hints == nil {
			cache.hints, _ = loadUpdateHints(root)
		}
		hint, known := cache.hints[ws]
		var proof string
		if known && updateID.MatchString(hint.ID) {
			proof = updateProof(root)
			if proof != "" && hint.Seal == domain.Hash([]string{ws, hint.ID, proof}) {
				j, err = readUpdate(root, ws, hint.ID, memo)
				if err == nil {
					return nil
				}
			}
			delete(cache.hints, ws)
		}
		entries, err := list(root, updateDir)
		if errors.Is(err, os.ErrNotExist) {
			return noUpdate()
		}
		if err != nil {
			return err
		}
		if len(entries) >= updateIndexThreshold && proof == "" {
			proof = updateProof(root)
			if proof != "" {
				// The initial enumeration only established the size threshold.
				// Enclose the authoritative enumeration between evidence reads.
				entries, err = list(root, updateDir)
				if err != nil {
					return err
				}
			}
		}
		j, err = scanUpdates(ctx, root, ws, entries, memo)
		if err == nil && proof != "" && proof == updateProof(root) {
			if cache.hints == nil || len(cache.hints) >= 1024 {
				cache.hints = map[string]updateHint{}
			}
			cache.hints[ws] = updateHint{j.Report.ID, domain.Hash([]string{ws, j.Report.ID, proof})}
			saveUpdateHint(root, ws, cache.hints[ws])
		}
		return err
	})
	return j, err
}
func noUpdate() error {
	return domain.Fail("RESOURCE_NOT_FOUND", "No saved update for this workspace.")
}

func scanUpdates(ctx context.Context, root *os.Root, ws string, entries []os.DirEntry, memo *updateReadCache) (updateJournal, error) {
	type candidate struct {
		id       string
		modified time.Time
	}
	// Resolve the directory once, while retaining no-follow checks for each entry.
	dir, err := root.OpenRoot(updateDir)
	if err != nil {
		return updateJournal{}, err
	}
	defer dir.Close()
	candidates := make([]candidate, 0, len(entries))
	for _, entry := range entries {
		if ctx.Err() != nil {
			return updateJournal{}, ctx.Err()
		}
		id, ok := strings.CutSuffix(entry.Name(), ".json")
		if !ok || !updateID.MatchString(id) {
			continue
		}
		info, err := dir.Lstat(entry.Name())
		if err != nil {
			return updateJournal{}, err
		}
		if !info.Mode().IsRegular() {
			return updateJournal{}, domain.Fail("IO_FAILED", "Invalid workspace update file.")
		}
		candidates = append(candidates, candidate{id, info.ModTime()})
	}
	slices.SortFunc(candidates, func(a, b candidate) int {
		if diff := b.modified.Compare(a.modified); diff != 0 {
			return diff
		}
		return strings.Compare(b.id, a.id)
	})
	for _, entry := range candidates {
		j, err := readUpdate(root, ws, entry.id, memo)
		if err == nil || gitProblemCode(err) != "RESOURCE_NOT_FOUND" {
			return j, err
		}
	}
	return updateJournal{}, noUpdate()
}
func (s *Store) LatestWorkspaceUpdate(ctx context.Context, ws string) (WorkspaceUpdate, error) {
	j, err := s.savedUpdate(ctx, ws, "", false)
	if err == nil {
		err = s.recoverUpdateGroups(ctx, &j)
	}
	if err != nil {
		return WorkspaceUpdate{}, err
	}
	return j.Report, nil
}
