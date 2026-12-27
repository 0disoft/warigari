package storage

import (
	"context"
	"slices"
	"warigari/internal/domain"
)

const updatePageSize = 12

type UpdatePageQuery struct {
	IncludeFlow bool   `json:"includeFlow"`
	ID          string `json:"planId"`
	State       string `json:"state"`
	Page        int    `json:"page"`
	Revision    string `json:"revision"`
}
type UpdatePage struct {
	Flow *UpdateFlow `json:"flow,omitempty"`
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
	page := projectUpdate(j.Report, revision, q)
	if q.IncludeFlow && j.Intent != nil {
		flow, err := s.describeUpdate(ctx, ws, j.Report.ID, j)
		if err != nil {
			return UpdatePage{}, err
		}
		ids := make([]string, 0, len(page.Projects))
		for _, row := range page.Projects {
			ids = append(ids, row.ID)
		}
		flow.Compact(ids)
		page.Flow = &flow
	}
	return page, nil
}

func projectUpdate(r WorkspaceUpdate, revision string, q UpdatePageQuery) UpdatePage {
	out := UpdatePage{WorkspaceUpdate: r, Revision: revision, Counts: map[string]int{}, PageSize: updatePageSize}
	for i := range r.Projects {
		state := r.Projects[i].State
		out.Counts[state]++
		if q.State == "" || state == q.State {
			out.Total++
		}
	}
	out.PageCount = max(1, (out.Total+updatePageSize-1)/updatePageSize)
	out.Page = min(max(q.Page, 1), out.PageCount)
	skip := (out.Page - 1) * updatePageSize
	out.Projects = make([]UpdateRow, 0, updatePageSize)
	out.Operations = slices.Clone(r.Operations)
	for _, row := range r.Projects {
		if q.State != "" && row.State != q.State {
			continue
		}
		if skip > 0 {
			skip--
			continue
		}
		// Detach optional pointers from the immutable cached journal.
		row.Branch = copyUpdateValue(row.Branch)
		row.Upstream = copyUpdateValue(row.Upstream)
		row.Incoming = copyUpdateValue(row.Incoming)
		row.Outgoing = copyUpdateValue(row.Outgoing)
		out.Projects = append(out.Projects, row)
		if len(out.Projects) == updatePageSize {
			break
		}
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
