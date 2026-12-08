package domain

import (
	"slices"
	"strings"
)

type RestoreProfileEntry struct {
	PlacementID string `json:"placementId"`
	SourceID    string `json:"sourceId"`
	Role        string `json:"role"`
	Commit      string `json:"commit"`
}

type RestoreProfileRevision struct {
	Revision string                `json:"revision"`
	Name     string                `json:"name"`
	Entries  []RestoreProfileEntry `json:"entries"`
}

type RestoreProfile struct {
	ID        string                   `json:"id"`
	Revisions []RestoreProfileRevision `json:"revisions"`
}

func (p RestoreProfile) Current() RestoreProfileRevision {
	return p.Revisions[len(p.Revisions)-1]
}

func NewRestoreProfileRevision(previous, name string, entries []RestoreProfileEntry) RestoreProfileRevision {
	entries = slices.Clone(entries)
	slices.SortFunc(entries, func(a, b RestoreProfileEntry) int { return strings.Compare(a.PlacementID, b.PlacementID) })
	return RestoreProfileRevision{Revision: Hash([]any{previous, name, entries}), Name: name, Entries: entries}
}

func validateRestoreProfiles(profiles []RestoreProfile) error {
	ids, names := map[string]bool{}, map[string]bool{}
	for _, profile := range profiles {
		if len(profile.Revisions) == 0 || ids[profile.ID] {
			return Fail("CATALOG_INVALID", "Restore profile IDs must be unique and have revision history.")
		}
		name := Fold(profile.Current().Name)
		if names[name] {
			return Fail("CATALOG_INVALID", "Restore profile names must be unique.")
		}
		ids[profile.ID], names[name] = true, true
		previous := ""
		for _, revision := range profile.Revisions {
			if strings.TrimSpace(revision.Name) == "" || revision.Name != strings.TrimSpace(revision.Name) {
				return Fail("CATALOG_INVALID", "Restore profile names must be nonblank and trimmed.")
			}
			expected := NewRestoreProfileRevision(previous, revision.Name, revision.Entries)
			if revision.Revision != expected.Revision || !slices.Equal(revision.Entries, expected.Entries) {
				return Fail("CATALOG_INVALID", "Restore profile revisions must match their content and history.")
			}
			for i := 1; i < len(revision.Entries); i++ {
				if revision.Entries[i-1].PlacementID == revision.Entries[i].PlacementID {
					return Fail("CATALOG_INVALID", "A restore profile can pin each placement only once.")
				}
			}
			previous = revision.Revision
		}
	}
	return nil
}
