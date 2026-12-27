// Package domain owns portable data and validation independently of transports.
package domain

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
)

type Fault struct {
	Code    string
	Message string
}

func (e *Fault) Error() string        { return e.Message }
func Fail(code, message string) error { return &Fault{code, message} }

func ID(prefix string) string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic("system randomness is unavailable")
	}
	b[6] = (b[6] & 15) | 64
	b[8] = (b[8] & 63) | 128
	return fmt.Sprintf("%s_%x-%x-%x-%x-%x", prefix, b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}

var requestIDPattern = regexp.MustCompile(`^req_[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)

func ValidRequestID(id string) bool { return requestIDPattern.MatchString(id) }

type GitHub struct {
	Host  string `json:"host"`
	Owner string `json:"owner"`
	Name  string `json:"name"`
}

// SameGitHub compares repository identity across URL spellings and transport protocols.
func SameGitHub(a, b *GitHub) bool {
	if a == nil || b == nil {
		return a == b
	}
	return strings.EqualFold(a.Host, b.Host) && strings.EqualFold(a.Owner, b.Owner) && strings.EqualFold(a.Name, b.Name)
}

type Scan struct {
	Disabled []string `json:"defaultExclusionsDisabled"`
	Patterns []string `json:"ignorePatterns"`
}
type Category struct {
	ID       string  `json:"id"`
	ParentID *string `json:"parentId"`
	Name     string  `json:"name"`
}
type Repository struct {
	ID            string            `json:"id"`
	CategoryID    *string           `json:"categoryId"`
	DirectoryName string            `json:"directoryName"`
	GitHub        *GitHub           `json:"github"`
	Tags          []string          `json:"tags,omitempty"`
	Description   string            `json:"description,omitempty"`
	Source        *RepositorySource `json:"-"`
}
type Workspace struct {
	ID           string       `json:"id"`
	Name         string       `json:"name"`
	Scan         Scan         `json:"scan"`
	Categories   []Category   `json:"categories"`
	Repositories []Repository `json:"repositories"`
}
type Catalog struct {
	Format     string           `json:"format"`
	Version    int              `json:"schemaVersion"`
	Workspaces []Workspace      `json:"workspaces"`
	Profiles   []RestoreProfile `json:"-"`
}
type Diagnostic struct {
	Code      string `json:"code"`
	Message   string `json:"message"`
	EntityID  string `json:"entityId,omitempty"`
	Retryable *bool  `json:"retryable,omitempty"`
}
type Binding struct {
	EntityID          string  `json:"entityId"`
	Kind              string  `json:"kind"`
	ActualPath        string  `json:"actualRelativePath"`
	Orphaned          bool    `json:"orphaned"`
	AppliedRevision   *string `json:"appliedCatalogRevision"`
	DirectoryIdentity *string `json:"directoryIdentity,omitempty"`
}
type LocalWorkspace struct {
	WorkspaceID    string       `json:"workspaceId"`
	Root           string       `json:"root"`
	TargetRevision *string      `json:"targetCatalogRevision"`
	Bindings       []Binding    `json:"bindings"`
	Diagnostics    []Diagnostic `json:"diagnostics"`
}
type Sync struct {
	Repository       GitHub  `json:"repository"`
	Branch           string  `json:"branch"`
	Account          string  `json:"githubAccount"`
	Transport        string  `json:"transport"`
	AcceptedRevision *string `json:"acceptedCatalogRevision"`
	RemoteRevision   *string `json:"remoteRevision"`
}
type LocalState struct {
	Format     string           `json:"format"`
	Version    int              `json:"schemaVersion"`
	DeviceID   string           `json:"deviceId"`
	Revision   string           `json:"stateRevision,omitempty"`
	ActiveID   *string          `json:"activeWorkspaceId"`
	Sync       *Sync            `json:"sync"`
	Workspaces []LocalWorkspace `json:"workspaces"`
}
type Receipt struct {
	PlanID              string `json:"planId"`
	RequestID           string `json:"requestId"`
	RequestDigest       string `json:"requestDigest"`
	Command             string `json:"command"`
	WorkspaceID         string `json:"workspaceId,omitempty"`
	CatalogRevision     string `json:"catalogRevision"`
	LocalRevision       string `json:"localRevision"`
	Reverted            bool   `json:"reverted,omitempty"`
	OperationID         string `json:"operationId,omitempty"`
	ProjectFilesChanged bool   `json:"projectFilesChanged,omitempty"`
}
type Snapshot struct {
	SyncBase     *Catalog   `json:"syncBase,omitempty"`
	Format       string     `json:"format"`
	Version      int        `json:"schemaVersion"`
	Catalog      Catalog    `json:"catalog"`
	Local        LocalState `json:"localState"`
	Receipts     []Receipt  `json:"receipts"`
	ReceiptIndex string     `json:"receiptIndex,omitempty"`
}

func Empty(deviceID string) Snapshot {
	s := Snapshot{Format: "warigari.snapshot", Version: 1, Catalog: EmptyCatalog(), Local: LocalState{Format: "warigari.local-state", Version: 1, DeviceID: deviceID, Workspaces: []LocalWorkspace{}}, Receipts: []Receipt{}}
	s.Refresh()
	return s
}

func Encode(value any) ([]byte, error) {
	var out bytes.Buffer
	encoder := json.NewEncoder(&out)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(value); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// CompareTimestamps orders validated journal timestamps by instant. RFC3339Nano
// trims trailing fractional zeros, so lexical order can reverse two events.
func CompareTimestamps(a, b string) int {
	left, _ := time.Parse(time.RFC3339Nano, a)
	right, _ := time.Parse(time.RFC3339Nano, b)
	return left.Compare(right)
}

func Digest(data []byte) string {
	sum := sha256.Sum256(data)
	return "sha256:" + hex.EncodeToString(sum[:])
}
func Hash(value any) string {
	data, err := Encode(value)
	if err != nil {
		panic("non-JSON domain value")
	}
	return Digest(data)
}

func Clone[T any](value T) T {
	data, _ := json.Marshal(value)
	var copy T
	if json.Unmarshal(data, &copy) != nil {
		panic("invalid domain clone")
	}
	return copy
}

func clonePtr[T any](value *T) *T {
	if value == nil {
		return nil
	}
	return new(*value)
}

func (c Catalog) Canonical() Catalog {
	c.Profiles = slices.Clone(c.Profiles)
	slices.SortFunc(c.Profiles, func(a, b RestoreProfile) int { return strings.Compare(a.ID, b.ID) })
	c.Workspaces = slices.Clone(c.Workspaces)
	sort.Slice(c.Workspaces, func(i, j int) bool { return c.Workspaces[i].ID < c.Workspaces[j].ID })
	for i := range c.Workspaces {
		w := &c.Workspaces[i]
		w.Scan.Disabled = slices.Clone(w.Scan.Disabled)
		w.Scan.Patterns = slices.Clone(w.Scan.Patterns)
		w.Categories = slices.Clone(w.Categories)
		for j := range w.Categories {
			w.Categories[j].ParentID = clonePtr(w.Categories[j].ParentID)
		}
		w.Repositories = slices.Clone(w.Repositories)
		sort.Slice(w.Categories, func(i, j int) bool { return w.Categories[i].ID < w.Categories[j].ID })
		sort.Slice(w.Repositories, func(i, j int) bool { return w.Repositories[i].ID < w.Repositories[j].ID })
		for j := range w.Repositories {
			r := &w.Repositories[j]
			r.CategoryID = clonePtr(r.CategoryID)
			r.GitHub = clonePtr(r.GitHub)
			if source := r.Source; source != nil {
				r.Source = &RepositorySource{ID: source.ID, Origin: clonePtr(source.Origin), Upstream: clonePtr(source.Upstream)}
			}
			// Empty tags are omitted from the canonical representation.
			r.Tags = append([]string(nil), r.Tags...)
			sort.Strings(r.Tags)
		}
		sort.Strings(w.Scan.Disabled)
	}
	return c
}
func (s LocalState) Canonical() LocalState {
	s.ActiveID = clonePtr(s.ActiveID)
	s.Sync = clonePtr(s.Sync)
	if s.Sync != nil {
		s.Sync.AcceptedRevision = clonePtr(s.Sync.AcceptedRevision)
		s.Sync.RemoteRevision = clonePtr(s.Sync.RemoteRevision)
	}
	s.Workspaces = slices.Clone(s.Workspaces)
	sort.Slice(s.Workspaces, func(i, j int) bool { return s.Workspaces[i].WorkspaceID < s.Workspaces[j].WorkspaceID })
	for i := range s.Workspaces {
		w := &s.Workspaces[i]
		w.TargetRevision = clonePtr(w.TargetRevision)
		w.Bindings = slices.Clone(w.Bindings)
		sort.Slice(w.Bindings, func(a, b int) bool {
			return w.Bindings[a].EntityID < w.Bindings[b].EntityID
		})
		for j := range w.Bindings {
			binding := &w.Bindings[j]
			binding.AppliedRevision = clonePtr(binding.AppliedRevision)
			binding.DirectoryIdentity = clonePtr(binding.DirectoryIdentity)
		}
		w.Diagnostics = slices.Clone(w.Diagnostics)
		for j := range w.Diagnostics {
			w.Diagnostics[j].Retryable = clonePtr(w.Diagnostics[j].Retryable)
		}
	}
	return s
}
func (s *Snapshot) Refresh() {
	s.Catalog = s.Catalog.Canonical()
	s.Local = s.Local.Canonical()
	s.Local.Revision = ""
	s.Local.Revision = Hash(s.Local)
}
func (s Snapshot) CatalogRevision() string { return Hash(s.Catalog.Canonical()) }
func (s Snapshot) Find(id string) (*Workspace, *LocalWorkspace) {
	var workspace *Workspace
	var local *LocalWorkspace
	for i := range s.Catalog.Workspaces {
		if s.Catalog.Workspaces[i].ID == id {
			workspace = &s.Catalog.Workspaces[i]
		}
	}
	for i := range s.Local.Workspaces {
		if s.Local.Workspaces[i].WorkspaceID == id {
			local = &s.Local.Workspaces[i]
		}
	}
	return workspace, local
}
