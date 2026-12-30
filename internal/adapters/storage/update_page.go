package storage

import (
	"context"
	"slices"
	"warigari/internal/domain"
)

const updatePageSize = 12

type UpdatePageQuery struct {
	IncludeCoverage bool   `json:"includeCoverage"`
	IncludeFlow     bool   `json:"includeFlow"`
	ID              string `json:"planId"`
	State           string `json:"state"`
	Page            int    `json:"page"`
	Revision        string `json:"revision"`
}
type UpdatePage struct {
	Coverage *UpdateCoverage `json:"coverage,omitempty"`
	Flow     *UpdateFlow     `json:"flow,omitempty"`
	WorkspaceUpdate
	Revision  string         `json:"revision"`
	Counts    map[string]int `json:"counts"`
	Total     int            `json:"total"`
	Page      int            `json:"page"`
	PageCount int            `json:"pageCount"`
	PageSize  int            `json:"pageSize"`
}

func (s *Store) WorkspaceUpdatePage(ctx context.Context, ws string, q UpdatePageQuery) (UpdatePage, error) {
	j, err := s.savedUpdate(ctx, ws, q.ID, true)
	if err != nil {
		return UpdatePage{}, err
	}
	before := len(j.Groups)
	if err = s.recoverUpdateGroups(ctx, &j); err != nil {
		return UpdatePage{}, err
	}
	revision := j.sourceDigest
	// A recovered Git batch can advance the visible report without rewriting it.
	if before != len(j.Groups) {
		revision = domain.Hash(j.Report)
	}
	if q.Revision != "" && q.Revision != revision {
		q.Page = 1
		q.State = ""
	}
	page := projectUpdate(j.Report, revision, q, j.index)
	if q.IncludeCoverage {
		var c UpdateCoverage
		if j.index != nil {
			c = j.index.coverage
		} else {
			c = updateCoverage(j.Intent, j.Report)
		}
		page.Coverage = &c
	}
	if q.IncludeFlow && j.Intent != nil {
		flow, err := s.describeUpdate(ctx, ws, j.Report.ID, j, &page)
		if err != nil {
			return UpdatePage{}, err
		}
		ids := make([]string, 0, len(page.Projects))
		for _, row := range page.Projects {
			ids = append(ids, row.ID)
		}
		flow.Compact(ids)
		flow.Details = nil
		page.Flow = &flow
	}
	return page, nil
}

func projectUpdate(r WorkspaceUpdate, revision string, q UpdatePageQuery, index *updatePageIndex) UpdatePage {
	out := UpdatePage{WorkspaceUpdate: r, Revision: revision, Counts: map[string]int{}, PageSize: updatePageSize}
	var offsets []int
	out.Total = len(r.Projects)
	if index != nil {
		for state, indices := range index.rows {
			out.Counts[state] = len(indices)
		}
		offsets = index.rows[q.State]
	} else {
		for i, row := range r.Projects {
			out.Counts[row.State]++
			if q.State != "" && row.State == q.State {
				offsets = append(offsets, i)
			}
		}
	}
	if q.State != "" {
		out.Total = len(offsets)
	}
	out.PageCount = max(1, (out.Total+updatePageSize-1)/updatePageSize)
	out.Page = min(max(q.Page, 1), out.PageCount)
	skip := (out.Page - 1) * updatePageSize
	out.Projects = make([]UpdateRow, 0, updatePageSize)
	out.Operations = slices.Clone(r.Operations)
	for k := skip; k < min(skip+updatePageSize, out.Total); k++ {
		pos := k
		if q.State != "" {
			pos = offsets[k]
		}
		row := r.Projects[pos]
		// Detach optional pointers from the immutable cached journal.
		row.Branch = copyUpdateValue(row.Branch)
		row.Upstream = copyUpdateValue(row.Upstream)
		row.Incoming = copyUpdateValue(row.Incoming)
		row.Outgoing = copyUpdateValue(row.Outgoing)
		out.Projects = append(out.Projects, row)
	}
	return out
}

func copyUpdateValue[T any](src *T) *T {
	if src == nil {
		return nil
	}
	value := *src
	return &value
}
