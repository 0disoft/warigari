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
	Cursor, Focus, Search, From, Until, OperationID string
	Aliases                                         []string
	all                                             bool
}

type OperationSummary struct {
	ID      string             `json:"id"`
	Kind    string             `json:"kind"`
	Command string             `json:"command"`
	State   string             `json:"state"`
	Time    string             `json:"time"`
	Actions []string           `json:"actions"`
	Error   *domain.Diagnostic `json:"error,omitempty"`
}

type HistoryRow struct {
	OperationSummary
	Next  string `json:"next,omitempty"`
	Row   any    `json:"row,omitempty"`
	paths []string
	file  *FileOperation
	at    time.Time
}

type HistoryPage struct {
	Operations    []map[string]any    `json:"operations"`
	GitOperations []HistoryGit        `json:"gitOperations"`
	SyncAttention []HistoryRow        `json:"syncAttention"`
	Finished      []HistoryRow        `json:"finished"`
	Actions       map[string][]string `json:"actions"`
	RecoveryIssue any                 `json:"recoveryIssue,omitempty"`
	Count         int                 `json:"count"`
	Page          int                 `json:"page"`
	PageCount     int                 `json:"pageCount"`
	Previous      string              `json:"previous,omitempty"`
	Next          string              `json:"next,omitempty"`
}

type OperationHistory struct {
	Entries   []OperationSummary `json:"entries"`
	Count     int                `json:"count"`
	Page      int                `json:"page"`
	PageCount int                `json:"pageCount"`
	Previous  string             `json:"previous,omitempty"`
	Next      string             `json:"next,omitempty"`
}

func (s *Store) OperationHistory(ctx context.Context, query HistoryQuery) (OperationHistory, error) {
	query.all = true
	history, err := s.HistoryPage(ctx, query)
	if err != nil {
		return OperationHistory{}, err
	}
	result := OperationHistory{Entries: make([]OperationSummary, 0, len(history.Finished)), Count: history.Count,
		Page: history.Page, PageCount: history.PageCount, Previous: history.Previous, Next: history.Next}
	for _, row := range history.Finished {
		result.Entries = append(result.Entries, row.OperationSummary)
	}
	return result, nil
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
	if order := b.at.Compare(a.at); order != 0 {
		return order
	}
	return strings.Compare(a.ID, b.ID)
}

func fileHistoryActions(op FileOperation) []string {
	actions := []string{}
	if op.Operation.State == "succeeded" {
		return actions
	}
	if op.Operation.State != "running" {
		actions = append(actions, "operation.resume")
	}
	if op.Operation.State != "cancelled" && !mustFinishDiscard(op) {
		actions = append(actions, "operation.cancel")
	}
	return actions
}

func gitHistoryActions(batch GitBatch) []string {
	if batch.State == "running" || batch.State == "interrupted" {
		return []string{"operation.cancel"}
	}
	if !batch.Plan.Offline && batch.State != "succeeded" && slices.ContainsFunc(batch.Items, func(item GitItem) bool { return item.State != "succeeded" }) {
		return []string{"operation.retry"}
	}
	return []string{}
}

func (page *HistoryPage) fileHistory(op FileOperation, files receiptIndex, all bool) (HistoryRow, bool) {
	entry := indexFileHistory(op)
	row := entry.row()
	row.paths = nil
	ended := row.State == "succeeded" || row.State == "cancelled"
	hasQuarantine := slices.ContainsFunc(op.Steps, func(step FileStep) bool { return step.Kind == "quarantine" && step.Done })
	if all {
		row.paths = entry.Paths
	} else if !all && (!ended || hasQuarantine) {
		detail := operationData(op, files)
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
			page.Actions[row.ID] = row.Actions
		}
	}
	return row, all || ended
}

func (s *Store) HistoryPage(ctx context.Context, q HistoryQuery) (HistoryPage, error) {
	page := HistoryPage{Operations: []map[string]any{}, GitOperations: []HistoryGit{}, SyncAttention: []HistoryRow{},
		Finished: []HistoryRow{}, Actions: map[string][]string{}}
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
	if q.all && !from.IsZero() && !until.IsZero() && !from.Before(until) {
		return page, domain.Fail("INVALID_ARGUMENT", "The operation history end must follow its start.")
	}
	var cursor HistoryRow
	if q.Cursor != "" {
		at, id, ok := strings.Cut(q.Cursor, "|")
		timestamp, err := time.Parse(time.RFC3339Nano, at)
		if !ok || err != nil || !gitOperationPattern.MatchString(id) {
			return page, domain.Fail("INVALID_ARGUMENT", "Invalid operation history cursor.")
		}
		cursor.OperationSummary = OperationSummary{Time: at, ID: id}
		cursor.at = timestamp
	}
	rows, needsFiles, err := s.collectIndexedHistory(ctx, q.all, &page)
	if err != nil {
		return page, err
	}
	var files []FileOperation
	var index receiptIndex
	if needsFiles {
		result, err := s.operate(ctx, "", "list", func(ops []FileOperation) { files = ops })
		if err != nil {
			return page, err
		}
		page.RecoveryIssue = result["recoveryIssue"]
		index = indexReceipts(files)
		for i := range files {
			row, include := page.fileHistory(files[i], index, q.all)
			if include {
				row.file = &files[i]
				rows = append(rows, row)
			}
		}
	}
	page.Count = len(rows)
	search := strings.ToLower(strings.TrimSpace(q.Search))
	for i := range rows {
		rows[i].at, _ = time.Parse(time.RFC3339Nano, rows[i].Time)
	}
	rows = slices.DeleteFunc(rows, func(row HistoryRow) bool {
		if q.OperationID != "" && row.ID != q.OperationID {
			return true
		}
		if !from.IsZero() && row.at.Before(from) || !until.IsZero() && !row.at.Before(until) {
			return true
		}
		if search == "" {
			return false
		}
		fields := []string{row.ID, row.Command, row.State}
		fields = append(fields, row.paths...)
		return !slices.Contains(q.Aliases, row.Command) && !slices.Contains(q.Aliases, row.State) &&
			!slices.ContainsFunc(fields, func(v string) bool { return strings.Contains(strings.ToLower(v), search) })
	})
	if q.all {
		page.Count = len(rows)
	}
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
	// New operations can move a saved cursor off a page boundary. Count
	// the previous and next steps from the actual window, keeping the
	// cursor anchored to the last operation the caller already saw.
	page.Page = 1 + (start+historyPageSize-1)/historyPageSize
	page.PageCount = page.Page + (len(rows)-end+historyPageSize-1)/historyPageSize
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
		if q.all {
			page.Finished = append(page.Finished, row)
			continue
		}
		if row.file != nil && row.Row == nil {
			row.Row = operationData(*row.file, index)
		}
		page.Finished = append(page.Finished, row)
	}
	if !q.all && len(page.Finished) > 0 {
		if err := s.loadHistoryDetails(ctx, page.Finished); err != nil {
			return page, err
		}
	}
	return page, nil
}
