package storage

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"warigari/internal/domain"
)

func historyFileFixture(t testing.TB, count int) (*Store, []HistoryRow) {
	t.Helper()
	ctx := t.Context()
	validator, err := domain.DefaultValidator()
	if err != nil {
		t.Fatal(err)
	}
	s, err := New(filepath.Join(t.TempDir(), "data"), validator)
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := s.Execute(ctx, change("workspace.create", "", map[string]any{"name": "Fixture", "root": t.TempDir()}))
	if err != nil {
		t.Fatal(err)
	}
	receipt, err := s.Execute(ctx, change("category.add", workspace.WorkspaceID, map[string]any{"name": "Listed", "parentId": nil}))
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(s.Directory, "operations")
	raw, err := os.ReadFile(filepath.Join(dir, receipt.OperationID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var original FileOperation
	if err := json.Unmarshal(raw, &original); err != nil {
		t.Fatal(err)
	}
	rows := make([]HistoryRow, 0, count)
	rows = append(rows, indexFileHistory(original).row())
	for i := 1; i < count; i++ {
		op := original
		file := *original.Plan.File
		op.Plan.File = &file
		op.Operation.ID = domain.ID("op")
		op.Plan.File.OperationID = op.Operation.ID
		op.Plan.RootEvidence = domain.Hash(op.Plan.File)
		op.Steps = slices.Clone(original.Steps)
		for j := range op.Steps {
			if op.Steps[j].Kind == "mkdir" {
				op.Steps[j].From = ".warigari/staging/" + op.Operation.ID + "/" + op.Steps[j].EntityID
			}
		}
		time := time.Unix(1760000000+int64(i), 0).UTC().Format(time.RFC3339Nano)
		op.Operation.Started, op.Operation.Finished = time, &time
		raw, err := domain.Encode(op)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, op.Operation.ID+".json"), raw, 0600); err != nil {
			t.Fatal(err)
		}
		rows = append(rows, indexFileHistory(op).row())
	}
	for i := range rows {
		rows[i].at, _ = time.Parse(time.RFC3339Nano, rows[i].Time)
	}
	slices.SortFunc(rows, compareHistory)
	return s, rows
}

func TestHistoryIndexReusesPagesAndRebuildsFromJournals(t *testing.T) {
	s, rows := historyFileFixture(t, 25)
	ctx := t.Context()
	first, err := s.OperationHistory(ctx, HistoryQuery{})
	if err != nil || first.Count != len(rows) || first.Next != historyRowCursor(rows[19]) {
		t.Fatalf("first page = %+v: %v", first, err)
	}
	metadata := filepath.Join(s.Directory, historyIndexFile)
	if _, err := os.Stat(metadata); err != nil {
		t.Fatal(err)
	}
	reopened, err := New(s.Directory, s.Validator)
	if err != nil {
		t.Fatal(err)
	}
	if err := reopened.locked(ctx, false, func(root *os.Root) error {
		_, reads, err := reopened.refreshHistoryIndex(ctx, root)
		if reads != 0 {
			t.Errorf("unchanged persisted index reread %d journals", reads)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	second, err := reopened.OperationHistory(ctx, HistoryQuery{Cursor: first.Next})
	if err != nil || second.Page != 2 || len(second.Entries) != 5 || second.Entries[0].ID != rows[20].ID {
		t.Fatalf("second page = %+v: %v", second, err)
	}
	filtered, err := reopened.OperationHistory(ctx, HistoryQuery{Search: "Listed", OperationID: rows[23].ID})
	if err != nil || len(filtered.Entries) != 1 || filtered.Entries[0].ID != rows[23].ID {
		t.Fatalf("indexed path search = %+v: %v", filtered, err)
	}
	ui, err := reopened.HistoryPage(ctx, HistoryQuery{Cursor: first.Next})
	if err != nil || len(ui.Finished) != 5 || ui.Finished[0].Row == nil || ui.Finished[0].ID != rows[20].ID {
		t.Fatalf("paged filesystem details = %+v: %v", ui, err)
	}
	if err := os.WriteFile(metadata, []byte("{damaged"), 0600); err != nil {
		t.Fatal(err)
	}
	reopened, err = New(s.Directory, s.Validator)
	if err != nil {
		t.Fatal(err)
	}
	rebuilt, err := reopened.OperationHistory(ctx, HistoryQuery{Cursor: first.Next})
	if err != nil || domain.Hash(rebuilt) != domain.Hash(second) {
		t.Fatalf("rebuilt page differs from the original: %+v: %v", rebuilt, err)
	}
	name := filepath.Join(s.Directory, "operations", rows[0].ID+".json")
	info, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	var corrupt FileOperation
	if err := json.Unmarshal(original, &corrupt); err != nil {
		t.Fatal(err)
	}
	corrupt.Operation.PlanID = domain.ID("plan")
	raw, err := domain.Encode(corrupt)
	if err != nil || len(raw) != len(original) {
		t.Fatalf("corruption fixture changed the byte count: %v", err)
	}
	if err := os.WriteFile(name, raw, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(name, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	_, err = reopened.OperationHistory(ctx, HistoryQuery{})
	requireCode(t, err, "SCHEMA_INVALID")
}

func TestOperationHistoryPaginatesEqualTimestampsWithinDateBounds(t *testing.T) {
	s, rows := historyFileFixture(t, historyPageSize+5)
	ids := make([]string, 0, len(rows))
	for _, row := range rows {
		ids = append(ids, row.ID)
	}
	slices.Sort(ids)
	const from = "2025-11-02T00:00:00Z"
	const until = "2025-11-03T00:00:00Z"
	for i, id := range ids {
		at := from
		switch i {
		case 0:
			at = "2025-11-01T23:59:59Z"
		case len(ids) - 1:
			at = until
		}
		name := filepath.Join(s.Directory, "operations", id+".json")
		raw, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		var op FileOperation
		if err := json.Unmarshal(raw, &op); err != nil {
			t.Fatal(err)
		}
		op.Operation.Started, op.Operation.Finished = at, &at
		updated, err := domain.Encode(op)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, updated, 0600); err != nil {
			t.Fatal(err)
		}
	}
	pageIDs := func(page OperationHistory) []string {
		result := make([]string, 0, len(page.Entries))
		for _, row := range page.Entries {
			result = append(result, row.ID)
		}
		return result
	}
	want := ids[1 : len(ids)-1]
	query := HistoryQuery{From: from, Until: until}
	first, err := s.OperationHistory(t.Context(), query)
	if err != nil || first.Count != len(want) || first.Page != 1 || first.PageCount != 2 ||
		first.Next == "" || !slices.Equal(pageIDs(first), want[:historyPageSize]) {
		t.Fatalf("first page at the inclusive bound: ids=%v, count=%d, next=%q, error=%v", pageIDs(first), first.Count, first.Next, err)
	}
	query.Cursor = first.Next
	second, err := s.OperationHistory(t.Context(), query)
	if err != nil || second.Count != len(want) || second.Page != 2 || second.PageCount != 2 ||
		second.Next != "" || !slices.Equal(pageIDs(second), want[historyPageSize:]) {
		t.Fatalf("continuation at equal timestamps: ids=%v, count=%d, next=%q, error=%v", pageIDs(second), second.Count, second.Next, err)
	}
}

func BenchmarkHistoryIndexPages(b *testing.B) {
	for _, count := range []int{1000, 10000} {
		b.Run(fmt.Sprint(count), func(b *testing.B) {
			s, rows := historyFileFixture(b, count)
			ctx := b.Context()
			cursor := historyRowCursor(rows[19])
			b.Run("read-all-journals", func(b *testing.B) {
				legacy := func() {
					result, err := s.operate(ctx, "", "list", func(ops []FileOperation) {
						if len(ops) != count {
							b.Fatalf("loaded %d out of %d journals", len(ops), count)
						}
					})
					if err != nil || result["recoveryIssue"] != nil {
						b.Fatalf("legacy query: %v %+v", err, result)
					}
				}
				legacy()
				b.ResetTimer()
				for b.Loop() {
					legacy()
				}
				b.ReportMetric(float64(count), "journals/op")
			})
			if _, err := s.OperationHistory(ctx, HistoryQuery{}); err != nil {
				b.Fatal(err)
			}
			for _, query := range []struct {
				name, cursor string
				start        int
			}{{"first", "", 0}, {"next", cursor, 20}} {
				b.Run(query.name, func(b *testing.B) {
					for b.Loop() {
						page, err := s.OperationHistory(ctx, HistoryQuery{Cursor: query.cursor})
						if err != nil || len(page.Entries) != historyPageSize || page.Entries[0].ID != rows[query.start].ID {
							b.Fatalf("indexed query: %+v %v", page, err)
						}
					}
					if err := s.locked(ctx, false, func(root *os.Root) error {
						_, reads, err := s.refreshHistoryIndex(ctx, root)
						b.ReportMetric(float64(reads), "journals/op")
						return err
					}); err != nil {
						b.Fatal(err)
					}
				})
			}
		})
	}
}

func TestOfflineCloneHistoryDoesNotOfferNetworkRetry(t *testing.T) {
	s, dir, ws, id, _ := handoffFixture(t)
	ctx := t.Context()
	head := gitFixture(t, dir, "rev-parse", "HEAD")
	if err := os.Rename(dir, filepath.Join(t.TempDir(), "original")); err != nil {
		t.Fatal(err)
	}
	if err := setPinnedFixtureCatalog(t, s, ws, true); err != nil {
		t.Fatal(err)
	}
	missingSeed := context.WithValue(ctx, offlineSeedKey{}, filepath.Join(t.TempDir(), "absent"))
	args := map[string]any{"repositoryIds": []string{id}, "checkoutRevision": head, "expectedRemote": "github.com/fixture/project"}
	plan, err := s.GitPrepare(missingSeed, change("repo.clone", ws, args), true)
	if err != nil || !plan.Offline || plan.Plan.State != "ready" {
		t.Fatalf("offline plan: %+v %v", plan, err)
	}
	batch, err := s.GitApply(missingSeed, plan, domain.ID("req"), domain.Hash(args))
	if err != nil || batch.State != "failed" {
		t.Fatalf("expected failed offline clone: %+v %v", batch, err)
	}
	_, err = s.GitRetry(ctx, batch.ID, []string{id}, domain.ID("req"), domain.Hash("retry"), false)
	requireCode(t, err, "PLAN_BLOCKED")
	page, err := s.HistoryPage(ctx, HistoryQuery{})
	if err != nil || len(page.GitOperations) != 1 || page.GitOperations[0].ID != batch.ID {
		t.Fatalf("missing offline failure: %+v %v", page, err)
	}
	if actions := page.Actions[batch.ID]; len(actions) != 0 {
		t.Errorf("recovery offered %v", actions)
	}
	history, err := s.OperationHistory(ctx, HistoryQuery{OperationID: batch.ID})
	if err != nil || len(history.Entries) != 1 || len(history.Entries[0].Actions) != 0 {
		t.Errorf("CLI history: %+v %v", history, err)
	}
	batch.State = "interrupted"
	if !slices.Equal(gitHistoryActions(batch), []string{"operation.cancel"}) {
		t.Fatal("lost stop action")
	}
	batch.State = "failed"
	batch.Plan.Offline = false
	if !slices.Equal(gitHistoryActions(batch), []string{"operation.retry"}) {
		t.Fatal("lost online retry")
	}
}

func TestHistoryNavigationAfterNewerOperationArrives(t *testing.T) {
	s, rows := historyFileFixture(t, 41)
	ctx := t.Context()
	newest := filepath.Join(s.Directory, "operations", rows[0].ID+".json")
	raw, err := os.ReadFile(newest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(newest); err != nil {
		t.Fatal(err)
	}
	first, err := s.OperationHistory(ctx, HistoryQuery{})
	if err != nil || first.Count != 40 || first.Next != historyRowCursor(rows[20]) {
		t.Fatalf("initial page: %+v, %v", first, err)
	}
	if err := os.WriteFile(newest, raw, 0600); err != nil {
		t.Fatal(err)
	}
	last, err := s.HistoryPage(ctx, HistoryQuery{Cursor: first.Next})
	if err != nil || len(last.Finished) != 20 || last.Finished[0].ID != rows[21].ID || last.Finished[19].ID != rows[40].ID {
		t.Fatalf("continuation lost its position: %+v, %v", last, err)
	}
	if last.Next != "" || last.Page != last.PageCount || last.Previous == "" {
		t.Fatalf("last page has inconsistent navigation: %d/%d, next=%q, previous=%q", last.Page, last.PageCount, last.Next, last.Previous)
	}
	back, err := s.OperationHistory(ctx, HistoryQuery{Cursor: last.Previous})
	if err != nil || back.Page <= 1 || back.Page != last.Page-1 || back.Next != first.Next || len(back.Entries) != 20 || back.Entries[0].ID != rows[1].ID {
		t.Fatalf("previous page cannot navigate to newest operation: %+v, %v", back, err)
	}
	top, err := s.HistoryPage(ctx, HistoryQuery{Cursor: back.Previous})
	if err != nil || top.Page != 1 || len(top.Finished) != 20 || top.Finished[0].ID != rows[0].ID {
		t.Fatalf("newest operation unreachable: %+v, %v", top, err)
	}
}
