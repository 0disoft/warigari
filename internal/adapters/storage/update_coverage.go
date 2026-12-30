package storage

import (
	"maps"
	"slices"
	"time"
)

type UpdateCoverage struct {
	Total            int    `json:"total"`
	Verified         int    `json:"verified"`
	Failed           int    `json:"failed"`
	Unchecked        int    `json:"unchecked"`
	Legacy           bool   `json:"legacy"`
	LatestVerifiedAt string `json:"latestVerifiedAt,omitempty"`
}

// Only a single observation for an original target can establish evidence.
func updateCoverage(i *updateIntent, r WorkspaceUpdate) UpdateCoverage {
	if i == nil || i.Targets == nil {
		return UpdateCoverage{Total: len(r.Projects), Unchecked: len(r.Projects), Legacy: true}
	}
	c := UpdateCoverage{Total: len(i.Targets)}
	positions := make(map[string]int, c.Total)
	for k, a := range i.Observations {
		if _, ok := i.Targets[a.ID]; !ok {
			continue
		}
		if _, exists := positions[a.ID]; exists {
			positions[a.ID] = -1
		} else {
			positions[a.ID] = k
		}
	}
	var latest time.Time
	for _, k := range positions {
		if k < 0 {
			continue
		}
		a := i.Observations[k]
		switch a.Remote {
		case "verified":
			at, err := time.Parse(time.RFC3339Nano, a.RemoteAt)
			if err != nil || at.IsZero() {
				continue
			}
			c.Verified++
			if at.After(latest) {
				latest = at
			}
		case "failed":
			c.Failed++
		}
	}
	if c.Verified > 0 {
		c.LatestVerifiedAt = latest.UTC().Format(time.RFC3339Nano)
	}
	c.Unchecked = c.Total - c.Verified - c.Failed
	return c
}

// Immutable, scoped to the single digest-checked, completed journal.
type updatePageIndex struct {
	rows         map[string][]int
	observations map[string][]int
	counts       map[string]int
	coverage     UpdateCoverage
}

func indexCompleted(j *updateJournal) *updatePageIndex {
	x := &updatePageIndex{rows: map[string][]int{}, counts: map[string]int{}, coverage: updateCoverage(j.Intent, j.Report)}
	for k, row := range j.Report.Projects {
		x.rows[row.State] = append(x.rows[row.State], k)
	}
	if j.Intent != nil {
		mergeObservations(j.Intent, j.Report)
		x.observations = make(map[string][]int, len(j.Intent.Observations))
		for k, a := range j.Intent.Observations {
			x.counts[a.State]++
			x.observations[a.ID] = append(x.observations[a.ID], k)
		}
	}
	return x
}

func (x *updatePageIndex) projectFlow(f *UpdateFlow, i updateIntent, rows []UpdateRow) {
	f.Counts = maps.Clone(x.counts)
	positions := make([]int, 0, len(rows))
	for _, row := range rows {
		positions = append(positions, x.observations[row.ID]...)
	}
	slices.Sort(positions)
	for _, k := range slices.Compact(positions) {
		f.Projects = append(f.Projects, i.Observations[k])
	}
}
