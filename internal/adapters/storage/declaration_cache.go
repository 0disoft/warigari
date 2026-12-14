package storage

import (
	"crypto/sha256"
	"os"
	"slices"
	"sync"
)

// Cache parsed declarations only. File reads, command discovery, version probes,
// credentials and checkout verification stay live for every inspection.
const declarationCapacity = 8192

type declarationKey struct{ directory, name string }
type declarationEntry struct {
	info   os.FileInfo
	hash   [32]byte
	source ProjectToolSource
	names  []string
}
type declarationCache struct {
	mu           sync.Mutex
	entries      map[declarationKey]declarationEntry
	order        []declarationKey
	cursor       int
	hits, misses uint64
}

func cloneSource(s ProjectToolSource) ProjectToolSource {
	s.Tools = slices.Clone(s.Tools)
	for i := range s.Tools {
		s.Tools[i].Versions = slices.Clone(s.Tools[i].Versions)
	}
	return s
}
func (c *declarationCache) get(k declarationKey, info os.FileInfo, hash [32]byte) (declarationEntry, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[k]
	if ok && e.hash == hash && os.SameFile(info, e.info) {
		c.hits++
		return e, true
	}
	c.misses++
	return declarationEntry{}, false
}
func (c *declarationCache) put(k declarationKey, e declarationEntry) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.entries == nil {
		c.entries = map[declarationKey]declarationEntry{}
	}
	if _, ok := c.entries[k]; !ok {
		if len(c.order) < declarationCapacity {
			c.order = append(c.order, k)
		} else {
			delete(c.entries, c.order[c.cursor])
			c.order[c.cursor] = k
			c.cursor = (c.cursor + 1) % declarationCapacity
		}
	}
	c.entries[k] = e
}
func (check projectToolCheck) declarations(directory string, info os.FileInfo, data []byte, source *ProjectToolSource, env *ProjectEnvironment) {
	key := declarationKey{directory, source.Path}
	hash := sha256.Sum256(data)
	if check.cache != nil {
		if entry, ok := check.cache.get(key, info, hash); ok {
			*source = cloneSource(entry.source)
			if source.Path == environmentFile {
				env.Names = slices.Clone(entry.names)
			}
			for i, t := range source.Tools {
				source.Tools[i].Command = check.command(t.Name)
			}
			return
		}
	}
	if source.Path == environmentFile {
		check.spec(source, data, env)
	} else {
		check.readDeclarations(source, data)
	}
	if check.cache != nil {
		check.cache.put(key, declarationEntry{info, hash, cloneSource(*source), slices.Clone(env.Names)})
	}
}
