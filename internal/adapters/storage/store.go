// Package storage owns transactional device metadata and journaled local file workflows.
package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/gofrs/flock"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
	"warigari/internal/adapters/discovery"
	"warigari/internal/adapters/gitclient"
	"warigari/internal/domain"
)

type Store struct {
	Git       *gitclient.Client
	Directory string
	Validator *domain.Validator
	// Fault is used only by interruption tests. Production leaves it nil.
	Fault func(string) error

	gitValidationMu sync.Mutex
	gitValidated    map[string]gitJournalEvidence

	syncValidationMu sync.Mutex
	syncValidated    map[string][32]byte

	fileValidationMu sync.Mutex
	fileValidated    map[string][32]byte

	stateValidationMu sync.Mutex
	validatedState    string
	workbench         workbenchObserver
	restoreGitConfig  discovery.GitConfigCache
	declarations      declarationCache
	syncPlacements    syncPlacementCache
	projectTree       projectTreeCache
	projectFacts      projectGitFactsCache
	historyIndex      historyIndex
	updates           updateReadCache
}
type Pending struct {
	Format  string  `json:"format"`
	Version int     `json:"schemaVersion"`
	Base    *string `json:"baseDigest"`
	Target  string  `json:"targetDigest"`
}
type Seed struct {
	Format   string `json:"format"`
	Version  int    `json:"schemaVersion"`
	DeviceID string `json:"deviceId"`
}
type View struct {
	Initialized bool
	Snapshot    domain.Snapshot
	Digest      *string
}

func New(directory string, validator *domain.Validator) (*Store, error) {
	if !filepath.IsAbs(directory) {
		return nil, domain.Fail("PATH_INVALID", "The application data directory must be absolute.")
	}
	return &Store{Directory: filepath.Clean(directory), Validator: validator}, nil
}

func (s *Store) locked(ctx context.Context, write bool, action func(*os.Root) error) error {
	return s.withStoreLock(ctx, write, ".lock", action)
}

func (s *Store) withStoreLock(ctx context.Context, write bool, lockName string, action func(*os.Root) error) error {
	return s.withStoreLockWait(ctx, write, lockName, 5*time.Second, action)
}

func (s *Store) withStoreLockWait(ctx context.Context, write bool, lockName string, wait time.Duration, action func(*os.Root) error) error {
	_, err := os.Stat(s.Directory)
	if errors.Is(err, os.ErrNotExist) && !write {
		return action(nil)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return domain.Fail("IO_FAILED", "The application data directory cannot be read.")
	}
	if write {
		if err := os.MkdirAll(s.Directory, 0700); err != nil {
			return domain.Fail("IO_FAILED", "The application data directory cannot be created.")
		}
	}
	canonical, err := filepath.EvalSymlinks(s.Directory)
	if err != nil {
		return domain.Fail("IO_FAILED", "The application data directory cannot be resolved.")
	}
	root, err := os.OpenRoot(canonical)
	if err != nil {
		return domain.Fail("IO_FAILED", "The private store cannot be opened.")
	}
	defer root.Close()
	if info, err := root.Lstat(lockName); err == nil && (info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() || info.Size() != 0) {
		return domain.Fail("IO_FAILED", "The store lock file is not a regular empty lock.")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return domain.Fail("IO_FAILED", "The store lock cannot be inspected.")
	}
	lock := flock.New(filepath.Join(canonical, lockName), flock.SetPermissions(0600))
	defer lock.Close()
	var ok bool
	if wait != 0 {
		deadline, cancel := context.WithTimeout(ctx, wait)
		defer cancel()
		ok, err = lock.TryLockContext(deadline, 10*time.Millisecond)
	} else if ctx.Err() == nil {
		ok, err = lock.TryLock()
	}
	if err != nil || !ok {
		if ctx.Err() != nil {
			return domain.Fail("CANCELLED", "The store operation was cancelled.")
		}
		return domain.Fail("STATE_LOCKED", "Another process is using the local store.")
	}
	return action(root)
}

func read(root *os.Root, name string) ([]byte, error) {
	return readMetadata(root, name, false)
}
func readMetadata(root *os.Root, name string, presize bool) ([]byte, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0 || info.Size() > domain.MaxDocumentBytes {
		return nil, domain.Fail("IO_FAILED", "A private metadata file is not a bounded regular file.")
	}
	file, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	actual, err := file.Stat()
	if err != nil || !os.SameFile(info, actual) {
		return nil, domain.Fail("IO_FAILED", "A metadata file changed while opening it.")
	}
	if presize && actual.Size() >= 0 && actual.Size() <= domain.MaxDocumentBytes {
		// Read one byte beyond the stat size to detect concurrent growth.
		buf := make([]byte, actual.Size()+1)
		n, e := io.ReadFull(file, buf)
		if int64(n) != actual.Size() || (e != io.ErrUnexpectedEOF && e != io.EOF) {
			return nil, domain.Fail("IO_FAILED", "A metadata file changed or could not be read.")
		}
		return buf[:n], nil
	}
	data, err := io.ReadAll(io.LimitReader(file, domain.MaxDocumentBytes+1))
	if err != nil || len(data) > domain.MaxDocumentBytes {
		return nil, domain.Fail("IO_FAILED", "A metadata file could not be read within its limit.")
	}
	return data, nil
}
func directory(root *os.Root, name string) error {
	if err := root.MkdirAll(name, 0700); err != nil {
		return err
	}
	info, err := root.Lstat(name)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return domain.Fail("IO_FAILED", "A metadata directory cannot be a link.")
	}
	return nil
}
func atomic(root *os.Root, name string, data []byte) error {
	if len(data) > domain.MaxDocumentBytes {
		return domain.Fail("SCHEMA_INVALID", "The metadata document exceeds its limit.")
	}
	if info, err := root.Lstat(name); err == nil && (!info.Mode().IsRegular() || info.Mode()&os.ModeSymlink != 0) {
		return domain.Fail("IO_FAILED", "An unexpected metadata target cannot be replaced.")
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	temporary := name + ".tmp-" + domain.ID("op")
	file, err := root.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(temporary)
	if _, err = file.Write(data); err == nil {
		err = file.Sync()
	}
	closeErr := file.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err := replace(root, temporary, name); err != nil {
		return err
	}
	return syncDirectory(root, filepath.Dir(name))
}

func (s *Store) snapshot(data []byte) (domain.Snapshot, error) {
	value, err := domain.Parse(data)
	if err != nil {
		return domain.Snapshot{}, err
	}
	object, ok := value.(map[string]any)
	if !ok {
		return domain.Snapshot{}, domain.Fail("SCHEMA_INVALID", "The state snapshot must be an object.")
	}
	for _, pair := range []struct {
		object map[string]any
		format string
	}{{object, "warigari.snapshot"}, {asObject(object["catalog"]), "warigari.catalog"}, {asObject(object["localState"]), "warigari.local-state"}} {
		if format, present := pair.object["format"]; present && format != pair.format {
			return domain.Snapshot{}, domain.Fail("SCHEMA_UNSUPPORTED", "This metadata format is not recognized; no writes are permitted.")
		}
	}
	for index, entry := range []map[string]any{object, asObject(object["catalog"]), asObject(object["localState"])} {
		if index == 1 && fmt.Sprint(entry["schemaVersion"]) == "2" {
			continue
		}
		if version, ok := entry["schemaVersion"]; ok && fmt.Sprint(version) != "1" {
			return domain.Snapshot{}, domain.Fail("SCHEMA_UNSUPPORTED", "This state version is unsupported. Upgrade before writing.")
		}
	}
	if err = s.Validator.Check("snapshot", value, nil); err != nil {
		return domain.Snapshot{}, err
	}
	if err = s.Validator.Check("catalog", object["catalog"], nil); err != nil {
		return domain.Snapshot{}, err
	}
	if err = s.Validator.Check("local-state", object["localState"], object["catalog"]); err != nil {
		return domain.Snapshot{}, err
	}
	var snapshot domain.Snapshot
	if json.Unmarshal(data, &snapshot) != nil {
		return domain.Snapshot{}, domain.Fail("SCHEMA_INVALID", "The state snapshot is malformed.")
	}
	if snapshot.SyncBase == nil && snapshot.Local.Sync != nil && snapshot.Local.Sync.AcceptedRevision != nil {
		return domain.Snapshot{}, domain.Fail("SCHEMA_INVALID", "Accepted baseline content is missing. Preserve the state and inspect recovery snapshots.")
	}
	if snapshot.SyncBase != nil {
		if err := s.Validator.Check("catalog", object["syncBase"], nil); err != nil {
			return domain.Snapshot{}, err
		}
		if snapshot.Local.Sync == nil || snapshot.Local.Sync.AcceptedRevision == nil || *snapshot.Local.Sync.AcceptedRevision != domain.Hash(snapshot.SyncBase.Canonical()) {
			return domain.Snapshot{}, domain.Fail("SCHEMA_INVALID", "The accepted sync baseline does not match its content revision.")
		}
	}
	check := domain.Clone(snapshot)
	check.Refresh()
	if check.Local.Revision != snapshot.Local.Revision {
		return domain.Snapshot{}, domain.Fail("SCHEMA_INVALID", "The local state checksum does not match. Preserve the file and inspect recovery snapshots.")
	}
	seen := map[string]bool{}
	for _, receipt := range snapshot.Receipts {
		if seen[receipt.RequestID] {
			return domain.Snapshot{}, domain.Fail("SCHEMA_INVALID", "The request ledger contains duplicate IDs.")
		}
		seen[receipt.RequestID] = true
	}
	return snapshot, nil
}

// currentSnapshot reuses validation only for previously checked state.json bytes.
func (s *Store) currentSnapshot(data []byte, digest string) (domain.Snapshot, error) {
	s.stateValidationMu.Lock()
	defer s.stateValidationMu.Unlock()
	if s.validatedState != digest {
		snapshot, err := s.snapshot(data)
		if err == nil {
			s.validatedState = digest
		}
		return snapshot, err
	}
	// Each caller receives independent slices and pointers to edit.
	var snapshot domain.Snapshot
	if err := json.Unmarshal(data, &snapshot); err != nil {
		return domain.Snapshot{}, domain.Fail("SCHEMA_INVALID", "The state snapshot is malformed.")
	}
	return snapshot, nil
}

func asObject(value any) map[string]any { result, _ := value.(map[string]any); return result }

func (s *Store) checkDocument(name string, data []byte) error {
	value, err := domain.Parse(data)
	if err != nil {
		return err
	}
	object := asObject(value)
	if version, present := object["schemaVersion"]; present && fmt.Sprint(version) != "1" &&
		!(name == "catalog" && fmt.Sprint(version) == "2") {
		return domain.Fail("SCHEMA_UNSUPPORTED", "This metadata version is unsupported. Upgrade before writing.")
	}
	if format, present := object["format"]; present && format != "warigari."+name {
		return domain.Fail("SCHEMA_UNSUPPORTED", "This metadata format is unsupported. Upgrade before writing.")
	}
	if name == "workspace-plan" {
		plan, _ := domain.Encode(object["plan"])
		if err := s.checkDocument("plan", plan); err != nil {
			return err
		}
		draft, _ := domain.Encode(object["draft"])
		if _, err := s.snapshot(draft); err != nil {
			return err
		}
	}
	return s.Validator.Check(name, value, nil)
}
func snapshotName(digest string) string {
	return "backups/snapshot-" + strings.TrimPrefix(digest, "sha256:") + ".json"
}

func (s *Store) backup(root *os.Root, data []byte) error {
	if err := directory(root, "backups"); err != nil {
		return err
	}
	name := snapshotName(domain.Digest(data))
	existing, err := read(root, name)
	if err == nil {
		if domain.Digest(existing) != domain.Digest(data) {
			return domain.Fail("IO_FAILED", "An immutable snapshot was changed.")
		}
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return atomic(root, name, data)
}

func (s *Store) loadBase(root *os.Root, recover bool) (View, error) {
	if root == nil {
		return View{}, nil
	}
	if seed, err := read(root, "device.json"); err == nil {
		if err = s.checkDocument("device", seed); err != nil {
			return View{}, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return View{}, domain.Fail("IO_FAILED", "Device identity cannot be read.")
	}
	current, err := read(root, "state.json")
	exists := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return View{}, domain.Fail("IO_FAILED", "The state snapshot cannot be read; no fallback state will be written.")
	}
	if _, err := read(root, "recovery.json"); err == nil {
		if !recover {
			return View{}, domain.Fail("STATE_LOCKED", "An approved recovery must finish before another preview.")
		}
		if err := s.finishRecovery(root); err != nil {
			return View{}, err
		}
		current, err = read(root, "state.json")
		if err != nil {
			return View{}, err
		}
		exists = true
	} else if !errors.Is(err, os.ErrNotExist) {
		return View{}, domain.Fail("IO_FAILED", "Recovery evidence is unreadable.")
	}
	var snapshot domain.Snapshot
	var digest string
	if exists {
		digest = domain.Digest(current)
		if snapshot, err = s.currentSnapshot(current, digest); err != nil {
			return View{}, err
		}
	}
	journal, journalErr := read(root, "pending.json")
	if journalErr == nil {
		if err := s.checkDocument("pending-write", journal); err != nil {
			return View{}, err
		}
		var pending Pending
		_ = json.Unmarshal(journal, &pending)
		baseMatches := (!exists && pending.Base == nil) || (exists && pending.Base != nil && digest == *pending.Base)
		targetMatches := exists && digest == pending.Target
		if !baseMatches && !targetMatches {
			return View{}, domain.Fail("PLAN_STALE", "Pending publication does not match the current file. No data was overwritten.")
		}
		target, err := read(root, snapshotName(pending.Target))
		if err != nil || domain.Digest(target) != pending.Target {
			return View{}, domain.Fail("IO_FAILED", "The pending snapshot is unavailable or changed.")
		}
		// The backup's digest was checked even when the target is already published.
		if !targetMatches {
			if snapshot, err = s.snapshot(target); err != nil {
				return View{}, err
			}
		}
		if err := s.checkReceiptIndex(root, snapshot); err != nil {
			return View{}, err
		}
		if !recover {
			return View{}, domain.Fail("STATE_LOCKED", "A committed write requires recovery before previewing another change.")
		}
		if !targetMatches {
			if err := atomic(root, "state.json", target); err != nil {
				return View{}, domain.Fail("IO_FAILED", "Pending state publication could not finish.")
			}
		}
		if err := atomic(root, "initialized", []byte("warigari.snapshot.v1\n")); err != nil {
			return View{}, err
		}
		if err := root.Remove("pending.json"); err != nil {
			return View{}, domain.Fail("IO_FAILED", "The completed journal could not be retired.")
		}
		if err := syncDirectory(root, "."); err != nil {
			return View{}, err
		}
		digest = pending.Target
		exists = true
	} else if !errors.Is(journalErr, os.ErrNotExist) {
		return View{}, domain.Fail("IO_FAILED", "The write journal is unreadable. No defaults will be saved.")
	} else if exists {
		if err := s.checkReceiptIndex(root, snapshot); err != nil {
			return View{}, err
		}
	}
	if !exists {
		if _, err := read(root, "initialized"); err == nil {
			return View{}, domain.Fail("IO_FAILED", "The state snapshot is missing after initialization. Select a recovery snapshot.")
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			return View{}, domain.Fail("IO_FAILED", "Initialization evidence is unreadable.")
		}
		if info, err := root.Lstat("backups"); err == nil && info.IsDir() {
			entries, err := list(root, "backups")
			if err != nil {
				return View{}, err
			}
			if len(entries) > 0 {
				return View{}, domain.Fail("IO_FAILED", "Snapshots exist but current state is missing. Select recovery explicitly.")
			}
		}
		return View{}, nil
	}
	return View{true, snapshot, &digest}, nil
}
func list(root *os.Root, name string) ([]os.DirEntry, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, domain.Fail("IO_FAILED", "A private metadata directory cannot be a link.")
	}
	directory, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer directory.Close()
	return directory.ReadDir(-1)
}

func (s *Store) Load(ctx context.Context) (View, error) {
	var view View
	err := s.locked(ctx, false, func(root *os.Root) error { var err error; view, err = s.load(root, true); return err })
	return view, err
}
func (s *Store) Seed(root *os.Root, persist bool) (string, error) {
	if root != nil {
		data, err := read(root, "device.json")
		if err == nil {
			if err := s.checkDocument("device", data); err != nil {
				return "", err
			}
			var seed Seed
			_ = json.Unmarshal(data, &seed)
			return seed.DeviceID, nil
		}
		if !errors.Is(err, os.ErrNotExist) {
			return "", domain.Fail("IO_FAILED", "The device identity is unreadable.")
		}
	}
	id := domain.ID("device")
	if persist {
		data, _ := domain.Encode(Seed{"warigari.device", 1, id})
		if err := atomic(root, "device.json", data); err != nil {
			return "", err
		}
	}
	return id, nil
}

func (s *Store) commit(root *os.Root, base View, target domain.Snapshot) error {
	_, err := s.commitWithIntent(root, base, target)
	return err
}

// commitWithIntent reports whether writing the recovery journal was attempted.
// A write can replace the journal before a directory sync reports failure.
func (s *Store) commitWithIntent(root *os.Root, base View, target domain.Snapshot) (bool, error) {
	target.Refresh()
	data, err := domain.Encode(target)
	if err != nil {
		return false, err
	}
	if _, err := s.snapshot(data); err != nil {
		return false, err
	}
	if err := s.checkReceiptIndex(root, target); err != nil {
		return false, err
	}
	if base.Initialized {
		old, err := read(root, "state.json")
		if err != nil || domain.Digest(old) != *base.Digest {
			return false, domain.Fail("PLAN_STALE", "Current state changed before publication.")
		}
		if err = s.backup(root, old); err != nil {
			return false, err
		}
	}
	if err = s.backup(root, data); err != nil {
		return false, err
	}
	if s.Fault != nil {
		if err = s.Fault("before-intent"); err != nil {
			return false, err
		}
	}
	journal, _ := domain.Encode(Pending{"warigari.pending-write", 1, base.Digest, domain.Digest(data)})
	if err = atomic(root, "pending.json", journal); err != nil {
		return true, err
	}
	if s.Fault != nil {
		if err = s.Fault("after-intent"); err != nil {
			return true, err
		}
	}
	if err = atomic(root, "state.json", data); err != nil {
		return true, err
	}
	if s.Fault != nil {
		if err = s.Fault("after-publish"); err != nil {
			return true, err
		}
	}
	if err = atomic(root, "initialized", []byte("warigari.snapshot.v1\n")); err != nil {
		return true, err
	}
	if err = root.Remove("pending.json"); err != nil {
		return true, err
	}
	return true, syncDirectory(root, ".")
}

var snapshotFile = regexp.MustCompile(`^snapshot-[a-f0-9]{64}\.json$`)

func (s *Store) Backups(ctx context.Context) ([]map[string]any, error) {
	result := []map[string]any{}
	err := s.locked(ctx, false, func(root *os.Root) error {
		if root == nil {
			return nil
		}
		entries, err := list(root, "backups")
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return domain.Fail("IO_FAILED", "Recovery snapshots cannot be listed.")
		}
		for _, entry := range entries {
			if !snapshotFile.MatchString(entry.Name()) {
				continue
			}
			data, err := read(root, "backups/"+entry.Name())
			if err != nil {
				continue
			}
			snapshot, err := s.snapshot(data)
			if err != nil || snapshotName(domain.Digest(data)) != "backups/"+entry.Name() {
				continue
			}
			info, err := entry.Info()
			if err != nil {
				return err
			}
			result = append(result, map[string]any{"id": entry.Name(), "catalogRevision": snapshot.CatalogRevision(), "localRevision": snapshot.Local.Revision, "workspaces": len(snapshot.Catalog.Workspaces), "savedAt": info.ModTime().UTC().Format(time.RFC3339Nano)})
		}
		return nil
	})
	return result, err
}

func (s *Store) load(root *os.Root, recover bool) (View, error) {
	view, err := s.loadBase(root, recover)
	if err != nil || root == nil || !view.Initialized {
		return view, err
	}
	if recover {
		ops, err := s.fileOperations(root, true)
		if err != nil {
			return view, err
		}
		return s.reconcileFiles(root, view, ops, func(string, error) {
			// Keep the last stored checkpoint readable. The operation's
			// workspace remains guarded until recovery or cancellation.
		})
	}
	return view, s.guardOperations(root)
}
