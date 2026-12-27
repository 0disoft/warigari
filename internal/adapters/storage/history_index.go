package storage

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"slices"
	"strings"

	"warigari/internal/domain"
)

const historyIndexFile = "history-index.json"
const historyIndexVersion = 3

var historySources = []struct{ directory, kind string }{
	{"operations", "file"}, {"git-operations", "git"}, {"sync-operations", "sync"},
}

type historyIndexEntry struct {
	Stamp            string           `json:"stamp"`
	Summary          OperationSummary `json:"summary"`
	Paths            []string         `json:"paths,omitempty"`
	Attention        bool             `json:"attention,omitempty"`
	Inspect          bool             `json:"inspect,omitempty"`
	Next             string           `json:"next,omitempty"`
	Restores         string           `json:"restores,omitempty"`
	RestoreWorkspace string           `json:"restoreWorkspace,omitempty"`
	RestorePlan      string           `json:"restorePlan,omitempty"`
	RestoreStarted   string           `json:"restoreStarted,omitempty"`
}

func (entry historyIndexEntry) row() HistoryRow {
	return HistoryRow{OperationSummary: entry.Summary, Next: entry.Next, paths: entry.Paths}
}

type historyIndexDocument struct {
	Version int                          `json:"schemaVersion"`
	Digest  string                       `json:"digest"`
	Entries map[string]historyIndexEntry `json:"entries"`
}

type historyIndex struct {
	entries   map[string]historyIndexEntry
	diskStamp string
}

func historyIndexDiskStamp(root *os.Root) string {
	info, err := root.Lstat(historyIndexFile)
	if err != nil || !info.Mode().IsRegular() {
		return ""
	}
	return historyJournalStamp(root, historyIndexFile, info)
}

func (index *historyIndex) load(root *os.Root) {
	index.entries = make(map[string]historyIndexEntry)
	raw, err := read(root, historyIndexFile)
	if err != nil {
		return
	}
	var document historyIndexDocument
	if json.Unmarshal(raw, &document) == nil && document.Version == historyIndexVersion &&
		document.Entries != nil && domain.Hash(document.Entries) == document.Digest {
		index.entries = document.Entries
		index.diskStamp = historyIndexDiskStamp(root)
	}
}

// refreshHistoryIndex runs under the metadata lock. Its content is disposable:
// a missing or damaged index never changes what the journals authorize.
func (s *Store) refreshHistoryIndex(ctx context.Context, root *os.Root) (map[string]historyIndexEntry, int, error) {
	index := &s.historyIndex
	if index.entries == nil {
		index.load(root)
	}
	next := make(map[string]historyIndexEntry, len(index.entries))
	reads := 0
	for _, source := range historySources {
		files, err := list(root, source.directory)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, reads, err
		}
		for _, file := range files {
			if err := ctx.Err(); err != nil {
				return nil, reads, domain.Fail("CANCELLED", "The history query was cancelled.")
			}
			name := file.Name()
			if !operationFile.MatchString(name) {
				continue
			}
			relative := source.directory + "/" + name
			info, err := file.Info()
			if err != nil {
				return nil, reads, err
			}
			if !info.Mode().IsRegular() || info.Size() > domain.MaxDocumentBytes {
				return nil, reads, domain.Fail("IO_FAILED", "A history journal is not a bounded regular file.")
			}
			stamp := historyJournalStamp(root, relative, info)
			id := strings.TrimSuffix(name, ".json")
			previous, known := index.entries[relative]
			if known && stamp != "" && previous.Stamp == stamp && previous.Summary.ID == id && previous.Summary.Kind == source.kind {
				next[relative] = previous
				continue
			}
			raw, err := read(root, relative)
			if err != nil {
				return nil, reads, err
			}
			reads++
			entry, err := s.indexHistoryJournal(source.kind, name, id, raw)
			if err != nil {
				return nil, reads, err
			}
			entry.Stamp = stamp
			next[relative] = entry
		}
	}
	changed := reads > 0 || len(next) != len(index.entries)
	index.entries = next
	if changed || index.diskStamp != historyIndexDiskStamp(root) {
		if raw, err := domain.Encode(historyIndexDocument{Version: historyIndexVersion, Digest: domain.Hash(next), Entries: next}); err == nil {
			if err := atomic(root, historyIndexFile, raw); err == nil {
				index.diskStamp = historyIndexDiskStamp(root)
			}
		}
	}
	return next, reads, nil
}

func (s *Store) indexHistoryJournal(kind, name, id string, raw []byte) (historyIndexEntry, error) {
	switch kind {
	case "file":
		op, err := s.decodeFileOperation(raw, name, false)
		if err != nil {
			return historyIndexEntry{}, err
		}
		return indexFileHistory(op), nil
	case "git":
		batch, err := s.decodeGitBatch(raw, id)
		if err != nil {
			return historyIndexEntry{}, err
		}
		return indexGitHistory(batch), nil
	default:
		operation, err := s.decodeSyncOperation(raw, id, false)
		if err != nil {
			return historyIndexEntry{}, err
		}
		return indexSyncHistory(operation), nil
	}
}

func indexFileHistory(op FileOperation) historyIndexEntry {
	entry := historyIndexEntry{Summary: OperationSummary{
		ID: op.Operation.ID, Kind: "file", Command: op.Plan.Command, State: op.Operation.State,
		Time: historyTime(op.Operation.Started, op.Operation.Finished), Actions: fileHistoryActions(op)},
		Inspect: active(op), Attention: op.Operation.State != "succeeded" && op.Operation.State != "cancelled",
		Restores: op.Plan.File.RestoreOperation}
	if op.Plan.Command == "trash.purge" {
		entry.Paths = append(entry.Paths, op.Plan.File.OriginalPath)
	}
	if len(op.Operation.Errors) > 0 {
		entry.Summary.Error = &op.Operation.Errors[len(op.Operation.Errors)-1]
	}
	for _, step := range op.Steps {
		entry.Paths = append(entry.Paths, step.From, step.To)
		entry.Attention = entry.Attention || (step.Kind == "quarantine" && step.Done)
	}
	if op.Operation.State == "cancelled" {
		entry.Next = "resume"
	}
	return entry
}

func indexGitHistory(batch GitBatch) historyIndexEntry {
	entry := historyIndexEntry{Summary: OperationSummary{
		ID: batch.ID, Kind: "git", Command: batch.Plan.Command, State: batch.State,
		Time: historyTime(batch.Started, batch.Finished), Actions: gitHistoryActions(batch)},
		Attention: batch.State != "succeeded", Inspect: batch.State == "running"}
	if isRestoreClone(batch) {
		entry.RestoreWorkspace = batch.Plan.Plan.WorkspaceID
		entry.RestorePlan = batch.Plan.Plan.ID
		entry.RestoreStarted = batch.Started
	}
	if outcome := gitBatchOutcome(batch.Items); outcome != "interrupted" && (outcome != batch.State || batch.Finished == nil) {
		entry.Inspect = true
	}
	for _, item := range batch.Items {
		entry.Inspect = entry.Inspect || (batch.Plan.Command == "repo.clone" && item.StageIdentity != "" && !item.Published)
		if entry.Summary.Error == nil {
			entry.Summary.Error = item.Error
		}
	}
	for _, target := range batch.Plan.Targets {
		entry.Paths = append(entry.Paths, target.Path)
	}
	return entry
}

func indexSyncHistory(operation SyncOperation) historyIndexEntry {
	entry := historyIndexEntry{Summary: OperationSummary{
		ID: operation.ID, Kind: "sync", Command: operation.Plan.Command, State: operation.State,
		Time: historyTime(operation.Started, operation.Finished), Error: operation.Error, Actions: []string{}},
		Attention: !operation.Accepted && (operation.State == "running" || operation.State == "interrupted") && !operation.Cancel}
	if entry.Attention {
		entry.Next = "sync"
		entry.Summary.Actions = append(entry.Summary.Actions, "operation.cancel")
		if operation.State == "interrupted" {
			entry.Summary.Actions = append(entry.Summary.Actions, "operation.resume")
		}
	}
	return entry
}

func (s *Store) collectIndexedHistory(ctx context.Context, all bool, page *HistoryPage) ([]HistoryRow, bool, error) {
	rows := []HistoryRow{}
	needsFiles := false
	err := s.locked(ctx, false, func(root *os.Root) error {
		if root == nil {
			return nil
		}
		if _, err := s.loadBase(root, true); err != nil {
			return err
		}
		entries, _, err := s.refreshHistoryIndex(ctx, root)
		if err != nil {
			return err
		}
		keys := make([]string, 0, len(entries))
		for name, entry := range entries {
			keys = append(keys, name)
			needsFiles = needsFiles || (entry.Summary.Kind == "file" && entry.Inspect)
		}
		slices.Sort(keys)
		var related []FileOperation
		if !needsFiles && !all {
			for _, name := range keys {
				entry := entries[name]
				if entry.Summary.Kind != "file" || (!entry.Attention && entry.Restores == "") {
					continue
				}
				op, err := s.historyFile(root, entry.Summary.ID)
				if err != nil {
					return err
				}
				related = append(related, op)
			}
		}
		outcomes := indexReceipts(related)
		fileDetails := make(map[string]FileOperation, len(related))
		for _, op := range related {
			fileDetails[op.Operation.ID] = op
		}
		for _, name := range keys {
			entry := entries[name]
			switch entry.Summary.Kind {
			case "file":
				if needsFiles {
					continue
				}
				if !all {
					entry.Paths = nil
					if op, ok := fileDetails[entry.Summary.ID]; ok && entry.Attention {
						row, ended := page.fileHistory(op, outcomes, false)
						if ended {
							rows = append(rows, row)
						}
						continue
					}
				}
			case "git":
				if entry.Inspect || (!all && entry.Attention) {
					batch, err := s.readGitBatchFile(root, entry.Summary.ID)
					if err != nil {
						return err
					}
					if entry.Inspect {
						if err := s.observeGitBatch(root, &batch); err != nil {
							return err
						}
					}
					entry = indexGitHistory(batch)
					if !all && entry.Attention {
						page.GitOperations = append(page.GitOperations, historyGit(batch))
						page.Actions[batch.ID] = entry.Summary.Actions
						continue
					}
				}
			case "sync":
				if !all && entry.Attention {
					page.SyncAttention = append(page.SyncAttention, entry.row())
					continue
				}
			}
			rows = append(rows, entry.row())
		}
		return nil
	})
	return rows, needsFiles, err
}

func (s *Store) historyFile(root *os.Root, id string) (FileOperation, error) {
	name := id + ".json"
	raw, err := read(root, "operations/"+name)
	if err != nil {
		return FileOperation{}, err
	}
	return s.decodeFileOperation(raw, name, false)
}

func (s *Store) loadHistoryDetails(ctx context.Context, rows []HistoryRow) error {
	return s.locked(ctx, false, func(root *os.Root) error {
		if root == nil {
			return domain.Fail("RESOURCE_NOT_FOUND", "The operation history directory changed.")
		}
		for i := range rows {
			row := &rows[i]
			if row.Row != nil {
				continue
			}
			switch row.Kind {
			case "file":
				op, err := s.historyFile(root, row.ID)
				if err != nil {
					return err
				}
				row.Row = operationData(op, nil)
			case "git":
				batch, err := s.readGitBatchFile(root, row.ID)
				if err != nil {
					return err
				}
				row.Row = historyGit(batch)
			}
		}
		return nil
	})
}
