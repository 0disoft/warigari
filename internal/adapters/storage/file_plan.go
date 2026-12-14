package storage

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
	"warigari/internal/adapters/discovery"
	"warigari/internal/adapters/fileops"
	"warigari/internal/adapters/gitremote"
	"warigari/internal/domain"
)

type FileStep struct {
	Kind     string `json:"kind"`
	EntityID string `json:"entityId"`
	From     string `json:"from"`
	To       string `json:"to"`
	Identity string `json:"identity"`
	Evidence string `json:"evidence"`
	Done     bool   `json:"done"`
}
type FileCheck struct {
	Path     string `json:"path"`
	Identity string `json:"identity"`
	Evidence string `json:"evidence"`
}
type FileDraft struct {
	OrphanCatalog        *domain.Catalog   `json:"orphanCatalog,omitempty"`
	OrphanSource         *domain.Workspace `json:"orphanSource,omitempty"`
	Root                 string            `json:"root"`
	RootIdentity         string            `json:"rootIdentity"`
	OperationID          string            `json:"operationId"`
	NewID                string            `json:"newEntityId"`
	SelectedID           string            `json:"selectedEntityId"`
	Skip                 bool              `json:"skip"`
	Adopt                bool              `json:"adopt"`
	Steps                []FileStep        `json:"steps"`
	Checks               []FileCheck       `json:"checks"`
	Parents              map[string]string `json:"parents"`
	Removed              []string          `json:"removedEntityIds"`
	Risk                 []string          `json:"riskReasons"`
	RestoreOperation     string            `json:"restoreOperationId"`
	RestoreEntity        string            `json:"restoreEntityId"`
	StructuralInspection bool              `json:"structuralInspection,omitempty"`
}

func (draft FileDraft) inspect(ctx context.Context, root *os.Root, source string) (fileops.Observation, error) {
	if draft.StructuralInspection {
		return fileops.InspectBinding(ctx, root, source)
	}
	return fileops.Inspect(ctx, root, source)
}

func fileCommand(command string) bool {
	switch command {
	case "category.add", "category.rename", "category.move", "category.edit", "category.remove", "repo.add", "repo.rename", "repo.move", "repo.edit", "repo.bind", "repo.remove", "repo.remove-checkout", "workspace.remove", "trash.restore", "category.place", "repo.place", "orphan.remove":
		return true
	}
	return false
}
func argString(args map[string]any, key string) string {
	if pointer, ok := args[key].(*string); ok && pointer != nil {
		return *pointer
	}
	value, _ := args[key].(string)
	return value
}
func optionalID(args map[string]any, key string) *string {
	value := argString(args, key)
	if value == "" {
		return nil
	}
	return &value
}
func hasID(ids []string, id string) bool {
	for _, value := range ids {
		if value == id {
			return true
		}
	}
	return false
}
func filePlacementApplied(b *domain.Binding, desired string, previous *domain.Binding, draft *FileDraft, command string) bool {
	if b.Orphaned || b.ActualPath != desired {
		return false
	}
	if b.Kind != "repository" || previous == nil || (!previous.Orphaned && previous.AppliedRevision != nil) {
		return true
	}
	if command == "repo.bind" {
		return b.EntityID == draft.SelectedID
	}
	// These moves verify the repository identities within each recorded source subtree.
	switch command {
	case "category.place", "category.rename", "category.move", "category.edit", "repo.place", "repo.rename", "repo.move", "repo.edit":
		for _, check := range draft.Checks {
			if under(previous.ActualPath, check.Path) {
				return true
			}
		}
	}
	return false
}

func under(value, parent string) bool { return value == parent || strings.HasPrefix(value, parent+"/") }

func hasSelectedAncestor(actualPath string, selectedPaths map[string]bool) bool {
	for {
		slash := strings.LastIndexByte(actualPath, '/')
		if slash < 0 {
			return false
		}
		actualPath = actualPath[:slash]
		if selectedPaths[actualPath] {
			return true
		}
	}
}

func editCategory(w *domain.Workspace, id string) *domain.Category {
	for i := range w.Categories {
		if w.Categories[i].ID == id {
			return &w.Categories[i]
		}
	}
	return nil
}
func editRepo(w *domain.Workspace, id string) *domain.Repository {
	for i := range w.Repositories {
		if w.Repositories[i].ID == id {
			return &w.Repositories[i]
		}
	}
	return nil
}

func setRepositoryMetadata(repository *domain.Repository, args map[string]any) {
	// HTTP and saved plans decode arrays as []any; native CLI arguments use []string.
	switch tags := args["tags"].(type) {
	case []string:
		repository.Tags = append([]string(nil), tags...)
	case []any:
		repository.Tags = make([]string, len(tags))
		for i, tag := range tags {
			repository.Tags[i] = tag.(string)
		}
	}
	if description, ok := args["description"].(string); ok {
		repository.Description = strings.TrimSpace(description)
	}
}

func (s *Store) prepareFiles(ctx context.Context, root *os.Root, view View, change Change, persist bool, seed *FileDraft) (WorkspacePlan, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	originalChange := change
	_, changesPlacement := change.Arguments["directoryName"]
	unplacedOnly, _ := change.Arguments["unplacedOnly"].(bool)
	metadataOnly := change.Command == "repo.edit" && (!changesPlacement || unplacedOnly)
	base := view.Snapshot
	var orphanSource *domain.Workspace
	if change.Command == "orphan.remove" {
		_, local := base.Find(change.WorkspaceID)
		if local == nil {
			return WorkspacePlan{}, domain.Fail("RESOURCE_NOT_FOUND", "This orphan workspace has no local settings.")
		}
		id := argString(change.Arguments, "entityId")
		b := binding(local, id)
		if b == nil || !b.Orphaned {
			return WorkspacePlan{}, domain.Fail("INVALID_ARGUMENT", "Choose an explicitly retained orphan binding.")
		}
		var e error
		orphanSource, e = s.orphanSource(root, *local, id)
		if e != nil {
			return WorkspacePlan{}, e
		}
		base = restoreOrphanCatalog(base, *orphanSource)
		args := domain.Clone(change.Arguments)
		delete(args, "entityId")
		if b.Kind == "category" {
			change.Command = "category.remove"
			args["categoryId"] = id
		} else {
			change.Command = "repo.remove"
			args["repositoryId"] = id
		}
		change.Arguments = args
	}
	w, local := base.Find(change.WorkspaceID)
	draft := FileDraft{OperationID: domain.ID("op"), NewID: "", Steps: []FileStep{}, Checks: []FileCheck{}, Parents: map[string]string{}, Removed: []string{}, Risk: []string{}}
	if seed != nil {
		draft.OperationID = seed.OperationID
		draft.NewID = seed.NewID
		draft.Skip = seed.Skip
		draft.Adopt = seed.Adopt
	}
	if draft.NewID == "" {
		if change.Command == "category.add" {
			draft.NewID = domain.ID("cat")
		}
		if change.Command == "repo.add" {
			draft.NewID = domain.ID("repo")
		}
	}
	if change.Command == "trash.restore" && w == nil {
		var err error
		base, err = s.restoreWorkspaceBase(root, base, change)
		if err != nil {
			return WorkspacePlan{}, err
		}
		w, local = base.Find(change.WorkspaceID)
	}
	if w == nil || local == nil {
		return WorkspacePlan{}, domain.Fail("RESOURCE_NOT_FOUND", "The explicit workspace is not configured on this device.")
	}
	canonical, _, err := VerifyRoot(local.Root, s.Directory, nil)
	if err != nil {
		return WorkspacePlan{}, err
	}
	if orphanSource != nil && base.Catalog.Version == 2 {
		// A standalone workspace omits v2 source IDs and remote definitions.
		draft.OrphanCatalog = &domain.Catalog{Format: base.Catalog.Format, Version: 2, Workspaces: []domain.Workspace{*orphanSource}}
	} else {
		draft.OrphanSource = orphanSource
	}
	draft.Root = canonical
	fsRoot, err := os.OpenRoot(canonical)
	if err != nil {
		return WorkspacePlan{}, err
	}
	defer fsRoot.Close()
	rootObservation, err := discovery.Observe(ctx, fsRoot, ".")
	if err != nil {
		return WorkspacePlan{}, err
	}
	if rootObservation.Kind != "category" {
		return WorkspacePlan{}, domain.Fail("GIT_STRUCTURE_UNSUPPORTED", "The workspace root is now a Git boundary; choose a different root before file operations.")
	}
	draft.RootIdentity, err = fileops.ID(fsRoot, ".")
	if err != nil {
		return WorkspacePlan{}, err
	}
	draft.Parents["."] = draft.RootIdentity
	target := domain.Clone(base)
	tw, tl := target.Find(change.WorkspaceID)
	desired := domain.WorkspacePaths(*w)
	selected := ""
	if strings.HasPrefix(change.Command, "category.") {
		selected = argString(change.Arguments, "categoryId")
	}
	if strings.HasPrefix(change.Command, "repo.") {
		selected = argString(change.Arguments, "repositoryId")
	}
	if selected == "" {
		selected = draft.NewID
	}
	draft.SelectedID = selected
	var removal any
	policy := argString(change.Arguments, "removalPolicy")
	if change.Command == "repo.remove-checkout" {
		policy = "quarantine"
		if permanent, _ := change.Arguments["permanent"].(bool); permanent {
			policy = "permanent-delete"
		}
		draft.StructuralInspection = true
	}
	ack, _ := change.Arguments["acknowledgeRisk"].(bool)
	if policy != "" {
		removal = map[string]any{"policy": policy, "acknowledgeRisk": ack}
	}
	var conflict error
	var actionKind, source, destination string
	if !draft.Skip {
		switch change.Command {
		case "category.place":
			if raw, isBatch := change.Arguments["categoryIds"]; isBatch {
				var selectedIDs []string
				payload, _ := json.Marshal(raw)
				if err := json.Unmarshal(payload, &selectedIDs); err != nil || len(selectedIDs) < 1 || len(selectedIDs) > 128 {
					return WorkspacePlan{}, domain.Fail("INVALID_ARGUMENT", "Select between one and 128 categories.")
				}
				draft.SelectedID = selectedIDs[0]
				conflict = s.prepareCategoryBatch(ctx, fsRoot, &draft, w, local, tl, desired, selectedIDs)
				break
			}
			if editCategory(tw, selected) == nil {
				return WorkspacePlan{}, domain.Fail("RESOURCE_NOT_FOUND", "The category was not found in the accepted catalog.")
			}
			actionKind = "move"
			existing := binding(local, selected)
			useExisting, _ := change.Arguments["useExisting"].(bool)
			if useExisting {
				destination = desired[selected]
				if existing != nil && (existing.Orphaned || existing.ActualPath != destination) {
					conflict = domain.Fail("BINDING_AMBIGUOUS", "A category bound elsewhere must be reviewed as a relocation.")
					break
				}
				draft.Adopt = true
			}
			if existing == nil || useExisting {
				actionKind = "mkdir"
			}
		case "repo.place":
			if editRepo(tw, selected) == nil {
				return WorkspacePlan{}, domain.Fail("RESOURCE_NOT_FOUND", "The repository was not found in the accepted catalog.")
			}
			actionKind = "move"
		case "category.add":
			tw.Categories = append(tw.Categories, domain.Category{ID: draft.NewID, ParentID: optionalID(change.Arguments, "parentId"), Name: argString(change.Arguments, "name")})
			actionKind = "mkdir"
		case "category.rename", "category.move", "category.edit":
			category := editCategory(tw, selected)
			if category == nil {
				return WorkspacePlan{}, domain.Fail("RESOURCE_NOT_FOUND", "The category was not found.")
			}
			if change.Command != "category.move" {
				category.Name = argString(change.Arguments, "name")
			}
			if change.Command != "category.rename" {
				category.ParentID = optionalID(change.Arguments, "parentId")
			}
			actionKind = "move"
		case "repo.add":
			source = argString(change.Arguments, "relativePath")
			if err = fileops.Relative(source, false); err != nil {
				return WorkspacePlan{}, err
			}
			observed, e := discovery.Observe(ctx, fsRoot, source)
			if e != nil {
				return WorkspacePlan{}, domain.Fail("RESOURCE_NOT_FOUND", "The existing repository directory is unavailable.")
			}
			if !observed.Registerable || observed.Kind != "repository" {
				return WorkspacePlan{}, domain.Fail("GIT_STRUCTURE_UNSUPPORTED", "Only an ordinary existing repository can be added.")
			}
			name := argString(change.Arguments, "directoryName")
			if name == "" {
				name = path.Base(source)
			}
			repository := domain.Repository{ID: draft.NewID, CategoryID: optionalID(change.Arguments, "categoryId"), DirectoryName: name, GitHub: observed.GitHub}
			setRepositoryMetadata(&repository, change.Arguments)
			tw.Repositories = append(tw.Repositories, repository)
			tl.Bindings = append(tl.Bindings, domain.Binding{EntityID: draft.NewID, Kind: "repository", ActualPath: source})
			actionKind = "move"
		case "repo.rename", "repo.move", "repo.edit":
			repository := editRepo(tw, selected)
			if repository == nil {
				return WorkspacePlan{}, domain.Fail("RESOURCE_NOT_FOUND", "The repository was not found.")
			}
			if change.Command == "repo.edit" {
				if unplacedOnly && binding(local, selected) != nil {
					conflict = domain.Fail("BINDING_AMBIGUOUS", "The repository already has a local binding. Review it before editing its placement.")
					break
				}
				setRepositoryMetadata(repository, change.Arguments)
				if !changesPlacement {
					break
				}
			}
			if change.Command != "repo.move" {
				repository.DirectoryName = argString(change.Arguments, "directoryName")
			}
			if change.Command != "repo.rename" {
				repository.CategoryID = optionalID(change.Arguments, "categoryId")
			}
			if !metadataOnly {
				actionKind = "move"
			}
		case "repo.bind":
			repository := editRepo(tw, selected)
			if repository == nil {
				return WorkspacePlan{}, domain.Fail("RESOURCE_NOT_FOUND", "The repository was not found.")
			}
			source = argString(change.Arguments, "relativePath")
			if err = fileops.Relative(source, false); err != nil {
				return WorkspacePlan{}, err
			}
			gitlab, err := gitLabForRepository(root, *repository)
			if err != nil {
				return WorkspacePlan{}, err
			}
			if expected := argString(change.Arguments, "expectedRemote"); expected != "" && expected != gitremote.Key(repository.GitHub, gitlab) {
				return WorkspacePlan{}, domain.Fail("PLAN_STALE", "The registered remote changed after the restore review.")
			}
			observed, e := discovery.Observe(ctx, fsRoot, source)
			if e != nil || !observedRemoteMatches(observed, *repository, gitlab) {
				conflict = domain.Fail("BINDING_AMBIGUOUS", "The selected folder does not match this repository identity.")
				break
			}
			if expected := argString(change.Arguments, "expectedDirectoryIdentity"); expected != "" && expected != observed.DirectoryIdentity {
				return WorkspacePlan{}, domain.Fail("PLAN_STALE", "The selected checkout was replaced. Search again.")
			}
			if commit := argString(change.Arguments, "expectedCommit"); commit != "" {
				if err := s.verifyCheckoutCommit(ctx, fsRoot, source, commit); err != nil {
					return WorkspacePlan{}, err
				}
			}
			for _, existing := range tl.Bindings {
				if existing.EntityID != selected && domain.Fold(existing.ActualPath) == domain.Fold(source) {
					return WorkspacePlan{}, domain.Fail("BINDING_AMBIGUOUS", "This directory is already bound to another entry.")
				}
			}
			if old := binding(tl, selected); old != nil {
				if old.ActualPath != source {
					if _, e := fsRoot.Lstat(old.ActualPath); !errors.Is(e, os.ErrNotExist) {
						conflict = domain.Fail("BINDING_AMBIGUOUS", "The old bound folder still exists or cannot be inspected; it will not be silently abandoned.")
						break
					}
				}
				old.ActualPath = source
				old.Orphaned = false
			} else {
				tl.Bindings = append(tl.Bindings, domain.Binding{EntityID: selected, Kind: "repository", ActualPath: source})
			}
			actionKind = "bind"
		case "repo.remove-checkout":
			conflict = s.prepareCheckoutRemoval(ctx, root, fsRoot, w, local, tl, &draft, ack, policy == "permanent-delete")
		case "category.remove", "repo.remove", "workspace.remove":
			removed := make(map[string]bool)
			remove := func(id string) {
				if !removed[id] {
					removed[id] = true
					draft.Removed = append(draft.Removed, id)
				}
			}
			if change.Command == "workspace.remove" {
				for _, c := range tw.Categories {
					remove(c.ID)
				}
				for _, r := range tw.Repositories {
					remove(r.ID)
				}
				for _, b := range tl.Bindings {
					remove(b.EntityID)
				}
				selected = ""
				draft.SelectedID = ""
			} else {
				original, exists := desired[selected]
				if !exists {
					return WorkspacePlan{}, domain.Fail("RESOURCE_NOT_FOUND", "The selected entity was not found.")
				}
				for id, p := range desired {
					if under(p, original) {
						remove(id)
					}
				}
			}
			categories := []domain.Category{}
			for _, c := range tw.Categories {
				if !removed[c.ID] {
					categories = append(categories, c)
				}
			}
			tw.Categories = categories
			repositories := []domain.Repository{}
			for _, r := range tw.Repositories {
				if !removed[r.ID] {
					repositories = append(repositories, r)
				}
			}
			tw.Repositories = repositories
			if policy == "quarantine" {
				selectedPaths := make(map[string]bool)
				for _, b := range local.Bindings {
					if removed[b.EntityID] {
						selectedPaths[b.ActualPath] = true
					}
				}
				tops := []domain.Binding{}
				for _, b := range local.Bindings {
					if removed[b.EntityID] && !hasSelectedAncestor(b.ActualPath, selectedPaths) {
						tops = append(tops, b)
					}
				}
				sort.Slice(tops, func(i, j int) bool { return tops[i].ActualPath < tops[j].ActualPath })
				for _, b := range tops {
					for _, other := range local.Bindings {
						if under(other.ActualPath, b.ActualPath) && !removed[other.EntityID] {
							conflict = domain.Fail("BINDING_AMBIGUOUS", "The selected subtree contains another entity's actual binding.")
						}
					}
					if conflict == nil {
						if e := s.verifyBoundTree(ctx, root, fsRoot, *w, *local, b.ActualPath); e != nil {
							conflict = e
							continue
						}
						step, e := s.observeMove(ctx, fsRoot, &draft, b.EntityID, b.ActualPath, ".warigari/trash/"+draft.OperationID+"/"+b.EntityID, "quarantine", ack)
						if e != nil {
							conflict = e
						} else {
							draft.Steps = append(draft.Steps, step)
						}
					}
				}
			}
			kept := []domain.Binding{}
			for _, b := range tl.Bindings {
				if !removed[b.EntityID] {
					kept = append(kept, b)
				}
			}
			tl.Bindings = kept
			if change.Command == "workspace.remove" {
				ws := []domain.Workspace{}
				ls := []domain.LocalWorkspace{}
				for _, item := range target.Catalog.Workspaces {
					if item.ID != change.WorkspaceID {
						ws = append(ws, item)
					}
				}
				for _, item := range target.Local.Workspaces {
					if item.WorkspaceID != change.WorkspaceID {
						ls = append(ls, item)
					}
				}
				target.Catalog.Workspaces = ws
				target.Local.Workspaces = ls
				if target.Local.ActiveID != nil && *target.Local.ActiveID == change.WorkspaceID {
					target.Local.ActiveID = nil
					if len(ls) > 0 {
						value := ls[0].WorkspaceID
						target.Local.ActiveID = &value
					}
				}
			}
		case "trash.restore":
			var e error
			target, draft, source, destination, e = s.restoreTarget(ctx, root, fsRoot, target, change, draft)
			if e != nil {
				conflict = e
			} else {
				actionKind = "restore"
			}
			tw, tl = target.Find(change.WorkspaceID)
			selected = draft.SelectedID
		default:
			return WorkspacePlan{}, domain.Fail("FEATURE_UNAVAILABLE", "This file command is unavailable.")
		}
		if orphanSource != nil {
			_, actualLocal := view.Snapshot.Find(change.WorkspaceID)
			for _, id := range draft.Removed {
				for _, current := range view.Snapshot.Catalog.Workspaces {
					if editCategory(&current, id) != nil || editRepo(&current, id) != nil {
						conflict = domain.Fail("BINDING_AMBIGUOUS", "The orphan subtree contains an identity still present in the accepted catalog.")
					}
				}
				if b := binding(actualLocal, id); b != nil && !b.Orphaned {
					conflict = domain.Fail("BINDING_AMBIGUOUS", "A current binding cannot be removed with an orphan subtree.")
				}
			}
			target.Catalog = domain.Clone(view.Snapshot.Catalog)
		}
		if conflict == nil {
			if err = s.Validator.CheckTyped("catalog", target.Catalog, nil); err != nil {
				var fault *domain.Fault
				if errors.As(err, &fault) && fault.Code == "NAME_CONFLICT" {
					conflict = err
				} else {
					return WorkspacePlan{}, err
				}
			}
		}
		if conflict == nil && actionKind != "" {
			targetPaths := domain.WorkspacePaths(*tw)
			if destination == "" {
				destination = targetPaths[selected]
			}
			if actionKind != "bind" && path.Dir(destination) != "." {
				conflict = verifyPlacementParent(ctx, fsRoot, tw, local, path.Dir(destination), targetPaths)
			}
			if actionKind != "bind" && source == "" && actionKind != "mkdir" {
				b := binding(tl, selected)
				if b == nil {
					conflict = domain.Fail("RESOURCE_NOT_FOUND", "The entity has no actual local binding. Bind it explicitly first.")
				} else {
					source = b.ActualPath
				}
			}
			if conflict == nil {
				if actionKind != "mkdir" && actionKind != "bind" && change.Command != "trash.restore" {
					if e := s.verifyBoundTree(ctx, root, fsRoot, *w, *local, source); e != nil {
						conflict = e
					}
				}
				if conflict == nil && actionKind == "move" && strings.HasPrefix(source, ".warigari/") {
					owner, e := s.ownedStage(root, *local, source)
					if e != nil {
						conflict = e
					} else {
						draft.RestoreOperation = owner
						actionKind = "restore"
					}
				}
			}
			if conflict == nil {
				conflict = s.preparePlacementSteps(ctx, fsRoot, &draft, tl, actionKind, source, destination)
			}
		}
	}
	sort.Strings(draft.Removed)
	if conflict != nil {
		target = domain.Clone(view.Snapshot)
		draft.Steps = []FileStep{}
		draft.Checks = []FileCheck{}
	}
	if draft.Skip {
		target = domain.Clone(view.Snapshot)
	}
	target.Refresh()
	revision := target.CatalogRevision()
	_, tl = target.Find(change.WorkspaceID)
	if tl != nil && conflict == nil && !draft.Skip && !metadataOnly {
		paths := map[string]string{}
		if tw, _ := target.Find(change.WorkspaceID); tw != nil {
			paths = domain.WorkspacePaths(*tw)
		}
		tl.TargetRevision = &revision
		previous := bindingsByID(local)
		for i := range tl.Bindings {
			b := &tl.Bindings[i]
			for _, check := range draft.Checks {
				if b.ActualPath == check.Path {
					value := domain.Digest([]byte(check.Identity))
					b.DirectoryIdentity = &value
				}
			}
			if filePlacementApplied(b, paths[b.EntityID], previous[b.EntityID], &draft, originalChange.Command) {
				b.AppliedRevision = &revision
			} else {
				b.AppliedRevision = nil
			}
		}
	}
	target.Refresh()
	target.Receipts = []domain.Receipt{}
	target.ReceiptIndex = ""
	if _, err = s.snapshotBytes(target); err != nil {
		return WorkspacePlan{}, err
	}
	plan := WorkspacePlan{Format: "warigari.workspace-plan", Version: 1, Plan: Plan{Format: "warigari.plan", Version: 1, ID: domain.ID("plan"), DeviceID: view.Snapshot.Local.DeviceID, WorkspaceID: change.WorkspaceID, CreatedAt: time.Now().UTC().Format(time.RFC3339Nano), State: "ready", CatalogRevision: view.Snapshot.CatalogRevision(), LocalRevision: view.Snapshot.Local.Revision, TargetCatalogRevision: target.CatalogRevision(), TargetLocalRevision: target.Local.Revision, Removal: removal, Preconditions: []any{}, Conflicts: []any{}}, Command: originalChange.Command, Arguments: originalChange.Arguments, RequestID: change.RequestID, RequestDigest: change.RequestDigest, BaseInitialized: true, RootEvidence: domain.Hash(draft), Draft: target, File: &draft}
	plan.Plan.Actions = metadataActions(view.Snapshot, target)
	if conflict != nil {
		plan.Plan.State = "blocked"
		code := "PRECONDITION_FAILED"
		message := conflict.Error()
		var fault *domain.Fault
		if errors.As(conflict, &fault) {
			code = fault.Code
		}
		if !hasID([]string{"PATH_CONFLICT", "NAME_CONFLICT", "BINDING_AMBIGUOUS", "PATH_INVALID", "RESOURCE_NOT_FOUND", "GIT_STRUCTURE_UNSUPPORTED", "PRECONDITION_FAILED"}, code) {
			code = "PRECONDITION_FAILED"
		}
		entity := draft.SelectedID
		if entity == "" && len(draft.Removed) > 0 {
			entity = draft.Removed[0]
		}
		if entity == "" {
			return plan, conflict
		}
		choices := []string{"skip", "choose-placement"}
		if change.Command == "repo.remove-checkout" {
			choices = []string{"skip"}
		}
		if change.Command == "category.add" {
			choices = append(choices, "bind-existing")
		}
		plan.Plan.Conflicts = append(plan.Plan.Conflicts, map[string]any{"id": domain.ID("conflict"), "code": code, "entityIds": []string{entity}, "message": message, "choices": choices})
	}
	if conflict == nil {
		plan.Plan.Actions, plan.Plan.Preconditions = fileActions(view.Snapshot, &plan, change.Command)
	}
	if err = s.Validator.CheckTyped("plan", plan.Plan, nil); err != nil {
		return plan, err
	}
	if persist {
		if err = directory(root, "plans"); err != nil {
			return plan, err
		}
		data, _ := domain.Encode(plan)
		if err = atomic(root, "plans/"+plan.Plan.ID+".json", data); err != nil {
			return plan, err
		}
	}
	return plan, nil
}

func checkoutDeletionPath(operationID, entityID string) string {
	return ".warigari/deleting/" + operationID + "/" + entityID
}

func (s *Store) prepareCheckoutRemoval(ctx context.Context, data, root *os.Root, w *domain.Workspace, local, target *domain.LocalWorkspace, draft *FileDraft, ack, permanent bool) error {
	id := draft.SelectedID
	repo, b := editRepo(w, id), binding(local, id)
	if repo == nil || repo.GitHub == nil || b == nil || b.Kind != "repository" || b.Orphaned {
		return domain.Fail("RESOURCE_NOT_FOUND", "Choose a locally bound GitHub checkout from the catalog.")
	}
	for _, other := range local.Bindings {
		if other.EntityID != id && under(domain.Fold(other.ActualPath), domain.Fold(b.ActualPath)) {
			return domain.Fail("BINDING_AMBIGUOUS", "The checkout contains another entity's local binding.")
		}
	}
	if err := s.verifyBoundTree(ctx, data, root, *w, *local, b.ActualPath); err != nil {
		return err
	}
	kind, destination := "quarantine", ".warigari/trash/"+draft.OperationID+"/"+id
	if permanent {
		kind, destination = "discard", checkoutDeletionPath(draft.OperationID, id)
	}
	step, err := s.observeMove(ctx, root, draft, id, b.ActualPath, destination, kind, ack)
	if err != nil {
		return err
	}
	if !matchesNativeDirectoryIdentity(b, step.Identity) {
		return domain.Fail("BINDING_AMBIGUOUS", "The checkout directory changed during inspection.")
	}
	draft.Steps = append(draft.Steps, step)
	if permanent {
		draft.Steps = append(draft.Steps, FileStep{
			Kind: "purge", EntityID: id, From: destination, To: destination, Identity: step.Identity,
		})
	}
	target.Bindings = slices.DeleteFunc(target.Bindings, func(b domain.Binding) bool { return b.EntityID == id })
	return nil
}

func (s *Store) verifyBoundTree(ctx context.Context, data, root *os.Root, workspace domain.Workspace, local domain.LocalWorkspace, source string) error {
	for _, b := range local.Bindings {
		if !under(b.ActualPath, source) {
			continue
		}
		actual, err := fileops.ID(root, b.ActualPath)
		if err != nil || !matchesNativeDirectoryIdentity(&b, actual) {
			return domain.Fail("BINDING_AMBIGUOUS", "A bound folder was replaced or lacks verified native identity. Explicitly re-scan/register or bind it before moving files.")
		}
		if b.Kind == "repository" {
			repository := editRepo(&workspace, b.EntityID)
			if repository == nil {
				return domain.Fail("BINDING_AMBIGUOUS", "The bound repository no longer matches its recorded remote identity.")
			}
			gitlab, err := gitLabForRepository(data, *repository)
			if err != nil {
				return err
			}
			observed, err := discovery.Observe(ctx, root, b.ActualPath)
			if err != nil || !observedRemoteMatches(observed, *repository, gitlab) {
				return domain.Fail("BINDING_AMBIGUOUS", "The bound repository no longer matches its recorded remote identity.")
			}
		}
		if b.Kind == "category" {
			observed, e := discovery.Observe(ctx, root, b.ActualPath)
			if e != nil || observed.Kind != "category" {
				return domain.Fail("BINDING_AMBIGUOUS", "A bound category became a repository or could not be verified.")
			}
		}

	}
	return nil
}
func (s *Store) ownedStage(root *os.Root, local domain.LocalWorkspace, source string) (string, error) {
	ops, err := s.operations(root)
	if err != nil {
		return "", err
	}
	for _, op := range ops {
		if op.Plan.File.Root != local.Root {
			continue
		}
		for _, step := range op.Steps {
			prefix := ""
			if step.Kind == "stage" && step.Done {
				prefix = step.To
			}
			if step.Kind == "mkdir" {
				prefix = step.From
			}
			if prefix != "" && strings.HasPrefix(prefix, ".warigari/staging/"+op.Operation.ID+"/") && under(source, prefix) {
				return op.Operation.ID, nil
			}
		}
	}
	return "", domain.Fail("PATH_INVALID", "Only a recorded owned staging location can be recovered by a project plan.")
}

func (s *Store) snapshotBytes(snapshot domain.Snapshot) (domain.Snapshot, error) {
	raw, _ := domain.Encode(snapshot)
	return s.snapshot(raw)
}
func (s *Store) parentGuard(root *os.Root, draft *FileDraft, p string) error {
	identity, err := fileops.ID(root, p)
	if err != nil {
		return domain.Fail("RESOURCE_NOT_FOUND", "The destination parent must be an existing, unlinked directory.")
	}
	if fileops.Volume(identity) != fileops.Volume(draft.RootIdentity) {
		return domain.Fail("PRECONDITION_FAILED", "Cross-volume folder operations are not supported.")
	}
	draft.Parents[p] = identity
	return nil
}
func (s *Store) destination(root *os.Root, draft *FileDraft, to, source string) error {
	if err := fileops.Relative(to, false); err != nil {
		return err
	}
	if err := s.parentGuard(root, draft, path.Dir(to)); err != nil {
		return err
	}
	info, err := root.Lstat(to)
	if err == nil {
		if draft.Adopt {
			return nil
		}
		if source != "" && domain.Fold(source) == domain.Fold(to) {
			old, e := root.Lstat(source)
			if e == nil && os.SameFile(info, old) {
				return nil
			}
		}
		return domain.Fail("PATH_CONFLICT", "The destination already exists. Select another placement or skip.")
	}
	if !errors.Is(err, os.ErrNotExist) {
		return domain.Fail("IO_FAILED", "The destination cannot be inspected.")
	}
	if draft.Adopt {
		return domain.Fail("RESOURCE_NOT_FOUND", "The explicitly selected existing directory is absent.")
	}
	return nil
}
func (s *Store) observeMove(ctx context.Context, root *os.Root, draft *FileDraft, id, from, to, kind string, ack bool) (FileStep, error) {
	step := FileStep{Kind: kind, EntityID: id, From: from, To: to}
	if err := fileops.Relative(from, kind == "restore"); err != nil {
		return step, err
	}
	observation, err := draft.inspect(ctx, root, from)
	if err != nil {
		return step, err
	}
	if fileops.Volume(observation.Identity) != fileops.Volume(draft.RootIdentity) {
		return step, domain.Fail("PRECONDITION_FAILED", "Cross-volume relocation is not supported.")
	}
	step.Identity = observation.Identity
	step.Evidence = observation.Evidence
	if err = s.parentGuard(root, draft, path.Dir(from)); err != nil {
		return step, err
	}
	if kind == "quarantine" || kind == "discard" {
		if observation.Repositories > 0 {
			draft.Risk = []string{"status-unknown"}
			if !ack {
				return step, domain.Fail("PRECONDITION_FAILED", "Removal includes repositories with unknown Git status. Explicit risk acknowledgment is required.")
			}
		}
	} else if from != to {
		if err = s.destination(root, draft, to, from); err != nil {
			return step, err
		}
	}
	draft.Checks = append(draft.Checks, FileCheck{from, observation.Identity, observation.Evidence})
	return step, nil
}

func fileActions(base domain.Snapshot, plan *WorkspacePlan, command string) ([]map[string]any, []any) {
	target, draft := plan.Draft, plan.File
	actions := []map[string]any{}
	guards := []any{}
	physical := []FileStep{}
	for i, step := range draft.Steps {
		if step.Kind == "stage" {
			continue
		}
		if i > 0 && draft.Steps[i-1].Kind == "stage" {
			step.From = draft.Steps[i-1].From
		}
		physical = append(physical, step)
	}
	add := func(action map[string]any, needed []string) {
		id := fmtAction(len(actions) + 1)
		action["id"] = id
		deps := []string{}
		if len(actions) > 0 {
			deps = append(deps, fmtAction(len(actions)))
		}
		action["dependsOn"] = deps
		actions = append(actions, action)
		for _, kind := range needed {
			guards = append(guards, map[string]any{"actionId": id, "kind": kind, "evidence": plan.RootEvidence})
		}
	}
	for _, action := range metadataActions(base, target) {
		if action["kind"] == "catalog-write" {
			add(map[string]any{"kind": "catalog-write", "targetRevision": target.CatalogRevision()}, nil)
		}
	}
	for _, step := range physical {
		switch step.Kind {
		case "mkdir":
			add(map[string]any{"kind": "mkdir", "entityId": step.EntityID, "path": step.To}, []string{"destination-absent"})
		case "quarantine":
			add(map[string]any{"kind": "quarantine", "entityId": step.EntityID, "path": step.From}, []string{"source-identity"})
		case "discard":
			add(map[string]any{"kind": "purge", "entityId": step.EntityID, "path": step.From}, []string{"source-identity", "destination-absent"})
		case "purge":
			// Staging and recursive deletion appear as one removal in the review.
		case "restore":
			add(map[string]any{"kind": "restore", "entityId": step.EntityID, "receiptOperationId": draft.RestoreOperation, "to": step.To}, []string{"source-identity", "destination-absent"})
		default:
			add(map[string]any{"kind": "move", "entityId": step.EntityID, "from": step.From, "to": step.To}, []string{"source-identity", "destination-absent"})
		}
	}
	if command == "repo.bind" || ((command == "category.add" || command == "category.place") && draft.Adopt) {
		for _, check := range draft.Checks {
			add(map[string]any{"kind": "bind", "entityId": draft.SelectedID, "path": check.Path}, []string{"source-identity"})
			break
		}
	}
	for _, id := range draft.Removed {
		add(map[string]any{"kind": "unbind", "entityId": id}, nil)
	}
	if command == "repo.remove-checkout" && len(physical) != 0 {
		add(map[string]any{"kind": "unbind", "entityId": draft.SelectedID}, nil)
	}
	for _, action := range metadataActions(base, target) {
		if action["kind"] == "catalog-write" {
			continue
		}
		copy := map[string]any{}
		for k, v := range action {
			if k != "id" && k != "dependsOn" {
				copy[k] = v
			}
		}
		add(copy, nil)
	}
	return actions, guards
}
func fmtAction(value int) string { return "act_" + strconv.Itoa(value) }
