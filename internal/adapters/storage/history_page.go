package storage

import (
	"context"
	"slices"
	"strings"
	"time"

	"warigari/internal/domain"
)

const historyPageSize = 20

type HistoryQuery struct {
	Cursor, Focus, Search, From, Until string
	Aliases                            []string
}

type HistoryRow struct {
	ID      string             `json:"id"`
	Kind    string             `json:"kind"`
	Command string             `json:"command"`
	State   string             `json:"state"`
	Time    string             `json:"time"`
	Next    string             `json:"next,omitempty"`
	Error   *domain.Diagnostic `json:"error,omitempty"`
	Row     any                `json:"row,omitempty"`
	paths   []string
	file    *FileOperation
	git     *GitBatch
}

type HistoryPage struct {
	Operations    []map[string]any `json:"operations"`
	GitOperations []HistoryGit     `json:"gitOperations"`
	SyncAttention []HistoryRow     `json:"syncAttention"`
	Finished      []HistoryRow     `json:"finished"`
	RecoveryIssue any              `json:"recoveryIssue,omitempty"`
	Count         int              `json:"count"`
	Page          int              `json:"page"`
	PageCount     int              `json:"pageCount"`
	Previous      string           `json:"previous,omitempty"`
	Next          string           `json:"next,omitempty"`
}

type HistoryGit struct {
	ID     string            `json:"id"`
	State  string            `json:"state"`
	Cancel bool              `json:"cancelRequested"`
	Plan   map[string]any    `json:"plan"`
	Items  []GitProgressItem `json:"items"`
}

func historyGit(batch GitBatch) HistoryGit {
	targets := make([]map[string]any, 0, len(batch.Plan.Targets))
	for _, target := range batch.Plan.Targets {
		targets = append(targets, map[string]any{"repository": map[string]string{"id": target.Repository.ID}, "path": target.Path})
	}
	items := make([]GitProgressItem, 0, len(batch.Items))
	for _, item := range batch.Items {
		items = append(items, GitProgressItem{EntityID: item.EntityID, State: item.State, Error: item.Error})
	}
	return HistoryGit{ID: batch.ID, State: batch.State, Cancel: batch.Cancel, Items: items, Plan: map[string]any{
		"command": batch.Plan.Command, "plan": map[string]string{"workspaceId": batch.Plan.Plan.WorkspaceID}, "targets": targets,
	}}
}

func historyTime(start string, finish *string) string {
	if finish != nil {
		return *finish
	}
	return start
}

func historyRowCursor(row HistoryRow) string {
	return row.Time + "|" + row.ID
}

func compareHistory(a, b HistoryRow) int {
	left, _ := time.Parse(time.RFC3339Nano, a.Time)
	right, _ := time.Parse(time.RFC3339Nano, b.Time)
	if order := right.Compare(left); order != 0 {
		return order
	}
	return strings.Compare(a.ID, b.ID)
}

func (s *Store) HistoryPage(ctx context.Context, q HistoryQuery) (HistoryPage, error) {
	page := HistoryPage{Operations: []map[string]any{}, GitOperations: []HistoryGit{}, SyncAttention: []HistoryRow{}, Finished: []HistoryRow{}}
	var from, until time.Time
	for _, bound := range []struct {
		raw string
		dst *time.Time
	}{{q.From, &from}, {q.Until, &until}} {
		if bound.raw != "" {
			var err error
			*bound.dst, err = time.Parse(time.RFC3339Nano, bound.raw)
			if err != nil {
				return page, domain.Fail("INVALID_ARGUMENT", "Invalid operation history date.")
			}
		}
	}
	var cursor HistoryRow
	if q.Cursor != "" {
		at, id, ok := strings.Cut(q.Cursor, "|")
		if _, err := time.Parse(time.RFC3339Nano, at); !ok || err != nil || !gitOperationPattern.MatchString(id) {
			return page, domain.Fail("INVALID_ARGUMENT", "Invalid operation history cursor.")
		}
		cursor = HistoryRow{Time: at, ID: id}
	}
	var files []FileOperation
	result, err := s.operate(ctx, "", "list", func(ops []FileOperation) { files = ops })
	if err != nil {
		return page, err
	}
	page.RecoveryIssue = result["recoveryIssue"]
	rows := make([]HistoryRow, 0, len(files))
	for i := range files {
		op := &files[i]
		row := HistoryRow{ID: op.Operation.ID, Kind: "file", Command: op.Plan.Command, State: op.Operation.State,
			Time: historyTime(op.Operation.Started, op.Operation.Finished), file: op}
		ended := row.State == "succeeded" || row.State == "cancelled"
		hasQuarantine := slices.ContainsFunc(op.Steps, func(step FileStep) bool { return step.Kind == "quarantine" && step.Done })
		if !ended || hasQuarantine {
			detail := operationData(*op, files)
			row.Row = detail
			activeQuarantine := false
			for _, receipt := range detail["quarantine"].([]map[string]any) {
				if value, ok := receipt["originalRelativePath"].(string); ok {
					row.paths = append(row.paths, value)
				}
				if value, ok := receipt["restoredRelativePath"].(*string); ok && value != nil {
					row.paths = append(row.paths, *value)
				}
				if receipt["state"] == "quarantined" {
					activeQuarantine = true
				}
			}
			if !ended || activeQuarantine {
				page.Operations = append(page.Operations, detail)
			}
		}
		if row.State == "cancelled" {
			row.Next = "resume"
		}
		if row.State == "succeeded" || row.State == "cancelled" {
			rows = append(rows, row)
		}
	}
	batches, err := s.GitOperations(ctx, "", "list")
	if err != nil {
		return page, err
	}
	for i := range batches {
		batch := &batches[i]
		if batch.State != "succeeded" {
			page.GitOperations = append(page.GitOperations, historyGit(*batch))
			continue
		}
		row := HistoryRow{ID: batch.ID, Kind: "git", Command: batch.Plan.Command, State: batch.State,
			Time: historyTime(batch.Started, batch.Finished), git: batch}
		for _, target := range batch.Plan.Targets {
			row.paths = append(row.paths, target.Path)
		}
		rows = append(rows, row)
	}
	syncs, err := s.SyncOperations(ctx, "", "list")
	if err != nil {
		return page, err
	}
	for _, operation := range syncs {
		row := HistoryRow{ID: operation.ID, Kind: "sync", Command: operation.Plan.Command, State: operation.State,
			Time: historyTime(operation.Started, operation.Finished), Error: operation.Error}
		switch {
		case !operation.Accepted && (operation.State == "running" || operation.State == "interrupted") && !operation.Cancel:
			row.Next = "sync"
			page.SyncAttention = append(page.SyncAttention, row)
		default:
			rows = append(rows, row)
		}
	}
	page.Count = len(rows)
	search := strings.ToLower(strings.TrimSpace(q.Search))
	rows = slices.DeleteFunc(rows, func(row HistoryRow) bool {
		at, _ := time.Parse(time.RFC3339Nano, row.Time)
		if !from.IsZero() && at.Before(from) || !until.IsZero() && !at.Before(until) {
			return true
		}
		fields := []string{row.ID, row.Command, row.State}
		fields = append(fields, row.paths...)
		return search != "" && !slices.Contains(q.Aliases, row.Command) && !slices.Contains(q.Aliases, row.State) &&
			!slices.ContainsFunc(fields, func(v string) bool { return strings.Contains(strings.ToLower(v), search) })
	})
	slices.SortFunc(rows, compareHistory)
	start := 0
	if q.Focus != "" {
		if index := slices.IndexFunc(rows, func(row HistoryRow) bool { return row.ID == q.Focus }); index >= 0 {
			start = index / historyPageSize * historyPageSize
		}
	} else if cursor.ID != "" {
		start = len(rows)
		if index := slices.IndexFunc(rows, func(row HistoryRow) bool { return compareHistory(row, cursor) > 0 }); index >= 0 {
			start = index
		}
		if start >= len(rows) && len(rows) > 0 {
			start = (len(rows) - 1) / historyPageSize * historyPageSize
		}
	}
	end := min(start+historyPageSize, len(rows))
	page.Page, page.PageCount = start/historyPageSize+1, max(1, (len(rows)+historyPageSize-1)/historyPageSize)
	if start > 0 {
		previous := max(0, start-historyPageSize)
		if previous > 0 {
			page.Previous = historyRowCursor(rows[previous-1])
		}
	}
	if end < len(rows) {
		page.Next = historyRowCursor(rows[end-1])
	}
	for _, row := range rows[start:end] {
		if row.file != nil && row.Row == nil {
			row.Row = operationData(*row.file, files)
		} else if row.git != nil {
			row.Row = historyGit(*row.git)
		}
		page.Finished = append(page.Finished, row)
	}
	return page, nil
}
