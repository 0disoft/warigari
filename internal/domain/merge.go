package domain

import (
	"encoding/json"
	"reflect"
	"sort"
	"strings"
)

type MergeConflict struct {
	ID       string   `json:"id"`
	Code     string   `json:"code"`
	EntityID string   `json:"entityId"`
	Field    string   `json:"field"`
	Base     any      `json:"base"`
	Local    any      `json:"local"`
	Remote   any      `json:"remote"`
	Choices  []string `json:"choices"`
}

func StableID(prefix string, value any) string {
	h := strings.TrimPrefix(Hash(value), "sha256:")[:32]
	return prefix + "_" + h[:8] + "-" + h[8:12] + "-4" + h[13:16] + "-8" + h[17:20] + "-" + h[20:]
}
func EmptyCatalog() Catalog {
	return Catalog{Format: "warigari.catalog", Version: 1, Workspaces: []Workspace{}}
}
func optionalID(id *string) any {
	if id == nil {
		return nil
	}
	return *id
}

func stringArray(values []string) any {
	if values == nil {
		return nil
	}
	items := make([]any, len(values))
	for i, value := range values {
		items[i] = value
	}
	return items
}

func flatten(c Catalog) map[string]map[string]any {
	out := map[string]map[string]any{}
	for _, profile := range c.Profiles {
		raw, _ := json.Marshal(profile.Revisions)
		var revisions []any
		_ = json.Unmarshal(raw, &revisions)
		out[profile.ID] = map[string]any{"kind": "restore-profile", "revisions": revisions}
	}
	for _, w := range c.Workspaces {
		out[w.ID] = map[string]any{"kind": "workspace", "name": w.Name, "scan": map[string]any{
			"defaultExclusionsDisabled": stringArray(w.Scan.Disabled), "ignorePatterns": stringArray(w.Scan.Patterns),
		}}
		for _, v := range w.Categories {
			out[v.ID] = map[string]any{"kind": "category", "workspaceId": w.ID, "name": v.Name, "parentId": optionalID(v.ParentID)}
		}
		for _, v := range w.Repositories {
			entry := map[string]any{"kind": "repository", "workspaceId": w.ID, "directoryName": v.DirectoryName, "categoryId": optionalID(v.CategoryID), "github": nil}
			if gh := v.GitHub; gh != nil {
				entry["github"] = map[string]any{"host": gh.Host, "owner": gh.Owner, "name": gh.Name}
			}
			if len(v.Tags) > 0 {
				tags := append([]string(nil), v.Tags...)
				sort.Strings(tags)
				entry["tags"] = stringArray(tags)
			}
			if v.Description != "" {
				entry["description"] = v.Description
			}
			if c.Version == 2 {
				source := RepositorySourceFor(v)
				raw, _ := json.Marshal(source)
				var fields map[string]any
				_ = json.Unmarshal(raw, &fields)
				fields["kind"] = "repository-source"
				out[source.ID] = fields
				delete(entry, "github")
				entry["sourceId"] = source.ID
			}
			out[v.ID] = entry
		}
	}
	return out
}
func unflatten(entries map[string]map[string]any, version int) (Catalog, bool) {
	c := EmptyCatalog()
	c.Version = version
	ids := []string{}
	sources := map[string]RepositorySource{}
	usedSources := map[string]bool{}
	incomplete := false
	for id := range entries {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		v := entries[id]
		if v["kind"] == "restore-profile" {
			profile := RestoreProfile{ID: id}
			raw, _ := json.Marshal(v["revisions"])
			if err := json.Unmarshal(raw, &profile.Revisions); err != nil {
				incomplete = true
			}
			c.Profiles = append(c.Profiles, profile)
		}
		if v["kind"] == "repository-source" {
			raw, _ := json.Marshal(v)
			var source RepositorySource
			_ = json.Unmarshal(raw, &source)
			sources[id] = source
		}
		if v["kind"] != "workspace" {
			continue
		}
		w := Workspace{ID: id, Name: v["name"].(string), Categories: []Category{}, Repositories: []Repository{}}
		raw, _ := json.Marshal(v["scan"])
		_ = json.Unmarshal(raw, &w.Scan)
		c.Workspaces = append(c.Workspaces, w)
	}
	for _, id := range ids {
		v := entries[id]
		if v["kind"] == "workspace" || v["kind"] == "repository-source" || v["kind"] == "restore-profile" {
			continue
		}
		for i := range c.Workspaces {
			w := &c.Workspaces[i]
			if w.ID != v["workspaceId"] {
				continue
			}
			raw, _ := json.Marshal(v)
			if v["kind"] == "category" {
				var e Category
				_ = json.Unmarshal(raw, &e)
				e.ID = id
				w.Categories = append(w.Categories, e)
			} else {
				var e Repository
				_ = json.Unmarshal(raw, &e)
				e.ID = id
				if c.Version == 2 {
					sourceID, _ := v["sourceId"].(string)
					source, found := sources[sourceID]
					if !found {
						incomplete = true
					} else {
						e.Source = &source
						e.GitHub = GitHubProjection(source)
						usedSources[sourceID] = true
					}
				}
				w.Repositories = append(w.Repositories, e)
			}
		}
	}
	return c.Canonical(), incomplete || len(sources) != len(usedSources)
}

type CatalogChangeCounts struct {
	Added   int `json:"added"`
	Changed int `json:"changed"`
	Removed int `json:"removed"`
}

// CatalogChanges compares portable entities by stable identity, as MergeCatalog does.
func CatalogChanges(before, after Catalog) CatalogChangeCounts {
	counts, _ := CatalogDiff(before, after, 0)
	return counts
}

type CatalogDelta struct {
	ID     string   `json:"entityId"`
	Change string   `json:"change"`
	Fields []string `json:"fields"`
	Before string   `json:"before,omitempty"`
	After  string   `json:"after,omitempty"`
}

// CatalogDiff returns exact totals and a deterministic, bounded detail sample.
func CatalogDiff(before, after Catalog, limit int) (CatalogChangeCounts, []CatalogDelta) {
	previous := flatten(before.Canonical())
	next := flatten(after.Canonical())
	var result CatalogChangeCounts
	rows := []CatalogDelta{}
	add := func(id, change string) {
		if limit > 0 {
			rows = append(rows, CatalogDelta{ID: id, Change: change, Fields: []string{}})
		}
	}
	for id, entry := range next {
		old, exists := previous[id]
		if !exists {
			result.Added++
			add(id, "added")
		} else if !reflect.DeepEqual(old, entry) {
			result.Changed++
			add(id, "changed")
		}
	}
	for id := range previous {
		if _, exists := next[id]; !exists {
			result.Removed++
			add(id, "removed")
		}
	}
	sort.Slice(rows, func(i, j int) bool { return rows[i].ID < rows[j].ID })
	if limit > 0 && len(rows) > limit {
		rows = rows[:limit]
	}
	for i := range rows {
		row := &rows[i]
		left, right := previous[row.ID], next[row.ID]
		name := func(entry map[string]any) string {
			for _, key := range []string{"directoryName", "name"} {
				if n, ok := entry[key].(string); ok {
					return n
				}
			}
			return ""
		}
		row.Before, row.After = name(left), name(right)
		if row.Change != "changed" {
			continue
		}
		for k, v := range left {
			if !reflect.DeepEqual(v, right[k]) {
				row.Fields = append(row.Fields, k)
			}
		}
		for k := range right {
			if _, ok := left[k]; !ok {
				row.Fields = append(row.Fields, k)
			}
		}
		sort.Strings(row.Fields)
	}
	return result, rows
}

// MergeCatalog compares portable fields, never JSON text or filesystem paths.
func MergeCatalog(base, local, remote Catalog, decisions map[string]string, v *Validator) (Catalog, []MergeConflict, error) {
	if base.Version != local.Version || local.Version != remote.Version {
		return Catalog{}, nil, Fail("SCHEMA_UNSUPPORTED", "Catalog versions differ. Review the catalog migration before syncing.")
	}
	b, l, r := flatten(base), flatten(local), flatten(remote)
	keys := map[string]bool{}
	for id := range b {
		keys[id] = true
	}
	for id := range l {
		keys[id] = true
	}
	for id := range r {
		keys[id] = true
	}
	ids := []string{}
	for id := range keys {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := map[string]map[string]any{}
	conflicts := []MergeConflict{}
	used := map[string]bool{}
	choose := func(id, field, code string, bv, lv, rv any) any {
		conflictID := StableID("conflict", []any{id, field, bv, lv, rv})
		choice, ok := decisions[conflictID]
		if ok {
			used[conflictID] = true
			if choice == "keep-local" {
				return lv
			}
			if choice == "use-remote" {
				return rv
			}
		}
		conflicts = append(conflicts, MergeConflict{conflictID, code, id, field, bv, lv, rv, []string{"keep-local", "use-remote"}})
		return lv
	}
	// flatten normalizes values to JSON types, so compare them structurally.
	for _, id := range ids {
		bv, bok := b[id]
		lv, lok := l[id]
		rv, rok := r[id]
		var value any
		if reflect.DeepEqual(lv, rv) {
			value = lv
		} else if bok && reflect.DeepEqual(lv, bv) {
			value = rv
		} else if bok && reflect.DeepEqual(rv, bv) {
			value = lv
		} else if !bok && !lok {
			value = rv
		} else if !bok && !rok {
			value = lv
		} else if !lok || !rok {
			value = choose(id, "entity", "DELETE_MODIFY_CONFLICT", bv, lv, rv)
		} else {
			fields := map[string]bool{}
			for k := range lv {
				fields[k] = true
			}
			for k := range rv {
				fields[k] = true
			}
			names := []string{}
			for k := range fields {
				names = append(names, k)
			}
			sort.Strings(names)
			merged := map[string]any{}
			for _, field := range names {
				a, lb, rb := bv[field], lv[field], rv[field]
				if reflect.DeepEqual(lb, rb) {
					merged[field] = lb
				} else if bok && reflect.DeepEqual(lb, a) {
					merged[field] = rb
				} else if bok && reflect.DeepEqual(rb, a) {
					merged[field] = lb
				} else {
					merged[field] = choose(id, field, "CATALOG_CONFLICT", a, lb, rb)
				}
			}
			value = merged
		}
		if m, ok := value.(map[string]any); ok && m != nil {
			out[id] = m
		}
	}
	// Retain invalid ownership edges as an explicit structural conflict, not a dropped entity.
	orphan := false
	for _, e := range out {
		if e["kind"] != "workspace" && e["kind"] != "repository-source" && e["kind"] != "restore-profile" {
			id, _ := e["workspaceId"].(string)
			if out[id] == nil || out[id]["kind"] != "workspace" {
				orphan = true
			}
		}
	}
	target, incomplete := unflatten(out, local.Version)
	if orphan || incomplete || v.CheckTyped("catalog", target, nil) != nil {
		value := choose("", "catalog", "CATALOG_CONFLICT", base, local, remote)
		raw, _ := json.Marshal(value)
		if json.Unmarshal(raw, &target) != nil {
			return target, conflicts, Fail("CATALOG_INVALID", "A structural conflict did not produce a catalog.")
		}
		if err := v.CheckTyped("catalog", target, nil); err != nil {
			return target, conflicts, err
		}
	}
	for id, choice := range decisions {
		if !used[id] || (choice != "keep-local" && choice != "use-remote") {
			return target, conflicts, Fail("INVALID_ARGUMENT", "A conflict decision is stale or is not an allowed explicit choice.")
		}
	}
	return target.Canonical(), conflicts, nil
}
