package storage

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"time"
	"warigari/internal/domain"
)

type SyncPlan struct {
	Format         string                 `json:"format"`
	Version        int                    `json:"schemaVersion"`
	ID             string                 `json:"id"`
	DeviceID       string                 `json:"deviceId"`
	Command        string                 `json:"command"`
	State          string                 `json:"state"`
	Created        string                 `json:"createdAt"`
	RequestID      string                 `json:"requestId"`
	Digest         string                 `json:"requestDigest"`
	Arguments      map[string]any         `json:"arguments"`
	Initialized    bool                   `json:"baseInitialized"`
	Before         domain.Snapshot        `json:"before"`
	Configuration  domain.Sync            `json:"configuration"`
	RemoteHead     string                 `json:"remoteHead"`
	RemotePresent  bool                   `json:"remoteCatalogPresent"`
	Remote         domain.Catalog         `json:"remote"`
	Target         domain.Catalog         `json:"target"`
	Decisions      map[string]string      `json:"decisions"`
	Conflicts      []domain.MergeConflict `json:"conflicts"`
	GitLabMappings []CatalogGitLabEntry   `json:"gitLabMappings,omitempty"`
	LegacyGitLab   []CatalogGitLabEntry   `json:"legacyGitLab,omitempty"`
}
type SyncOperation struct {
	Format    string             `json:"format"`
	Version   int                `json:"schemaVersion"`
	ID        string             `json:"id"`
	Plan      SyncPlan           `json:"plan"`
	RequestID string             `json:"requestId"`
	Digest    string             `json:"requestDigest"`
	State     string             `json:"state"`
	Commit    string             `json:"commit"`
	Started   string             `json:"startedAt"`
	Finished  *string            `json:"finishedAt"`
	Cancel    bool               `json:"cancelRequested"`
	Accepted  bool               `json:"metadataAccepted"`
	Error     *domain.Diagnostic `json:"error"`
}

var automaticCatalogDownloadDigest = domain.Hash("automatic catalog download")

func (operation SyncOperation) Trigger() string {
	if (operation.Plan.Command == "sync.download" && operation.Digest == automaticCatalogDownloadDigest) ||
		(operation.Plan.Command == "sync.upload" && operation.Digest == automaticCatalogUploadDigest) {
		return "automatic"
	}
	return "manual"
}

func (s *Store) syncView(root *os.Root, persist bool) (View, error) {
	view, e := s.load(root, true)
	if e != nil {
		return view, e
	}
	if !view.Initialized {
		id, e := s.Seed(root, persist)
		if e != nil {
			return view, e
		}
		view.Snapshot = domain.Empty(id)
	}
	return view, nil
}
func syncConnection(arguments map[string]any, previous *domain.Sync, account string) domain.Sync {
	configuration := domain.Sync{Account: account, Branch: argString(arguments, "branch"), Transport: argString(arguments, "transport")}
	raw, _ := json.Marshal(arguments["repository"])
	_ = json.Unmarshal(raw, &configuration.Repository)
	if configuration.Branch == "" {
		configuration.Branch = "main"
	}
	if configuration.Transport == "" {
		configuration.Transport = "https"
	}
	if previous != nil && previous.Repository == configuration.Repository && previous.Branch == configuration.Branch {
		configuration.AcceptedRevision = previous.AcceptedRevision
		configuration.RemoteRevision = previous.RemoteRevision
	}
	return configuration
}

func (s *Store) SyncPrepare(ctx context.Context, c Change, persist bool) (SyncPlan, error) {
	return s.prepareSync(ctx, c, syncPreparation{persist: persist})
}

type syncPreparation struct {
	persist        bool
	automatic      bool
	uploadRevision string
}

// Admission and replay checks share one lock. Remote inspection runs after release.
func (s *Store) beginSyncPlan(ctx context.Context, c Change, options syncPreparation) (View, SyncPlan, error) {
	var p SyncPlan
	var view View
	e := s.locked(ctx, options.persist, func(root *os.Root) error {
		var e error
		view, e = s.syncView(root, options.persist)
		if e != nil {
			return e
		}
		if options.automatic && c.Command == "sync.upload" {
			if e = checkAutomaticUpload(root, view.Snapshot, options.uploadRevision); e != nil {
				return e
			}
		}
		if options.automatic && view.Snapshot.Local.Sync == nil {
			return nil
		}
		if e = s.guardOperations(root); e != nil {
			return e
		}
		if options.automatic {
			// The background check uses a fresh request and keeps no preview.
			return nil
		}
		if r, e := s.receiptByRequest(root, view.Snapshot, c.RequestID, c.RequestDigest); e != nil {
			return e
		} else if r != nil {
			return domain.Fail("REQUEST_ID_REUSED", "This request has committed; inspect its original operation or use a fresh planning ID.")
		}
		plans, e := s.syncPlans(root)
		if e != nil {
			return e
		}
		for _, old := range plans {
			if old.RequestID == c.RequestID {
				if old.Digest != c.RequestDigest {
					return domain.Fail("REQUEST_ID_REUSED", "This sync request has another body.")
				}
				p = old
				return nil
			}
		}
		return nil
	})
	return view, p, e
}

func (s *Store) prepareSync(ctx context.Context, c Change, options syncPreparation) (SyncPlan, error) {
	view, p, e := s.beginSyncPlan(ctx, c, options)
	if e != nil || p.ID != "" {
		return p, e
	}
	configuration := domain.Sync{}
	if c.Command == "sync.connect" {
		account, e := s.selectedGitHub(ctx)
		if e != nil {
			return p, e
		}
		configuration = syncConnection(c.Arguments, view.Snapshot.Local.Sync, account)
		if configuration.Account == "" {
			return p, domain.Fail("USER_SELECTION_REQUIRED", "Authenticate and explicitly select a GitHub account before connecting.")
		}
	} else {
		if view.Snapshot.Local.Sync == nil {
			if options.automatic {
				return p, nil
			}
			return p, domain.Fail("USER_SELECTION_REQUIRED", "Connect a private catalog repository first.")
		}
		if options.automatic && c.Command == "sync.download" {
			// Attribute access and network failures to the actual plan input, not a later configuration.
			p.Configuration = *view.Snapshot.Local.Sync
		}
		if view.Snapshot.Local.Sync.AcceptedRevision != nil && view.Snapshot.SyncBase == nil {
			return p, domain.Fail("SCHEMA_INVALID", "The accepted baseline content is missing. Existing state was preserved.")
		}
		configuration = *view.Snapshot.Local.Sync
	}
	if e = s.syncAccess(ctx, configuration, c.Command == "sync.upload"); e != nil {
		return p, e
	}
	lock, cache, e := s.syncCache(ctx)
	if e != nil {
		return p, e
	}
	defer lock.Close()
	acceptedHead := ""
	autoDownload := options.automatic && c.Command == "sync.download"
	if autoDownload && view.Snapshot.SyncBase != nil && configuration.RemoteRevision != nil {
		acceptedHead = strings.TrimPrefix(*configuration.RemoteRevision, "git:")
	}
	head, remote, present, e := s.observeCatalog(ctx, cache, configuration, acceptedHead)
	if e != nil {
		return p, e
	}
	if autoDownload && ((head != "" && head == acceptedHead) || (!present && view.Snapshot.SyncBase == nil)) {
		p.Configuration, p.RemoteHead, p.RemotePresent = configuration, head, present || head == acceptedHead && head != ""
		return p, nil
	}
	if c.Command != "sync.connect" && view.Snapshot.SyncBase != nil && !present {
		return p, domain.Fail("SCHEMA_INVALID", "The previously accepted catalog file or branch is missing. Existing baselines and remote content were preserved.")
	}
	if c.Command == "sync.download" && !present {
		return p, domain.Fail("RESOURCE_NOT_FOUND", "This branch has no catalog.json. Upload a reviewed initial catalog first.")
	}
	if c.Arguments["gitLabRepositoryIds"] != nil {
		if view.Snapshot.Catalog.Version == 2 || c.Arguments["migrateCatalog"] == true {
			return p, domain.Fail("INVALID_ARGUMENT", "Use a reviewed repository source for a version 2 catalog.")
		}
		if _, e := s.readCatalogGitLab(ctx, cache, head); e != nil {
			return p, e
		}
	}
	p = SyncPlan{Format: "warigari.sync-plan", Version: 1, ID: domain.ID("plan"), DeviceID: view.Snapshot.Local.DeviceID, Command: c.Command, State: "ready", Created: time.Now().UTC().Format(time.RFC3339Nano), RequestID: c.RequestID, Digest: c.RequestDigest, Arguments: c.Arguments, Initialized: view.Initialized, Before: snapshotForPlan(view.Snapshot), Configuration: configuration, RemoteHead: head, RemotePresent: present, Remote: remote, Target: view.Snapshot.Catalog.Canonical(), Decisions: map[string]string{}, Conflicts: []domain.MergeConflict{}}
	if c.Command == "sync.upload" && c.Arguments["migrateCatalog"] == true {
		document, err := s.readCatalogGitLab(ctx, cache, head)
		if err != nil {
			return p, err
		}
		p.LegacyGitLab = document.Entries
	}
	if c.Command != "sync.connect" {
		p.Target, p.Conflicts, e = p.compareCatalog(s.Validator)
		if e != nil {
			return p, e
		}
		if len(p.Conflicts) > 0 {
			p.State = "blocked"
		}
	}
	e = s.locked(ctx, options.persist, func(root *os.Root) error {
		current, e := s.syncView(root, options.persist)
		if e != nil {
			return e
		}
		if current.Initialized != view.Initialized || current.Snapshot.CatalogRevision() != view.Snapshot.CatalogRevision() || current.Snapshot.Local.Revision != view.Snapshot.Local.Revision {
			return domain.Fail("PLAN_STALE", "Local state changed during the remote preview.")
		}
		p.GitLabMappings, e = selectedCatalogGitLab(root, p)
		if e != nil {
			return e
		}
		if e = s.validateSyncPlan(p); e != nil {
			return e
		}
		if options.persist {
			return s.saveSyncPlan(root, p)
		}
		return nil
	})
	return p, e
}
