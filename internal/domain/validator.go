package domain

import (
	"encoding/json"
	"fmt"
	"github.com/dlclark/regexp2"
	"github.com/santhosh-tekuri/jsonschema/v6"
	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
	"path"
	"regexp"
	"strings"
	"sync"
	"time"
	"unicode/utf16"
	"warigari"
)

type Issue struct {
	Layer   string `json:"layer"`
	Code    string `json:"code"`
	Message string `json:"message"`
}
type Validator struct{ schemas map[string]*jsonschema.Schema }
type regexAdapter struct {
	expression *regexp2.Regexp
	source     string
}

func (r regexAdapter) String() string { return r.source }
func (r regexAdapter) MatchString(value string) bool {
	ok, err := r.expression.MatchString(value)
	return err == nil && ok
}

type denyLoader struct{}

func (denyLoader) Load(string) (any, error) {
	return nil, fmt.Errorf("external schemas are not loaded")
}

var validatorOnce sync.Once
var sharedValidator *Validator
var validatorError error

func DefaultValidator() (*Validator, error) {
	validatorOnce.Do(func() { sharedValidator, validatorError = NewValidator() })
	return sharedValidator, validatorError
}
func NewValidator() (*Validator, error) {
	compiler := jsonschema.NewCompiler()
	compiler.DefaultDraft(jsonschema.Draft2020)
	compiler.AssertFormat()
	compiler.UseLoader(denyLoader{})
	compiler.UseRegexpEngine(func(source string) (jsonschema.Regexp, error) {
		re, err := regexp2.Compile(source, regexp2.ECMAScript|regexp2.Unicode)
		if err != nil {
			return nil, err
		}
		re.MatchTimeout = 100 * time.Millisecond
		return regexAdapter{re, source}, nil
	})
	resources := warigari.Contracts()["schemas"].(map[string]any)
	for id, document := range resources {
		if err := compiler.AddResource(id, document); err != nil {
			return nil, err
		}
	}
	v := &Validator{schemas: map[string]*jsonschema.Schema{}}
	for id := range resources {
		schema, err := compiler.Compile(id)
		if err != nil {
			return nil, err
		}
		v.schemas[id] = schema
	}
	return v, nil
}

func (v *Validator) Validate(name string, value any, catalog any) []Issue {
	if name == "catalog" && fmt.Sprint(object(value)["schemaVersion"]) == "2" {
		name = "catalog-v2"
	}
	schema := v.schemas["urn:warigari:schema:"+name+":1"]
	if schema == nil {
		return []Issue{{"schema", "SCHEMA_UNSUPPORTED", "The document schema is not supported."}}
	}
	if err := schema.Validate(value); err != nil {
		issues := []Issue{}
		var collect func(*jsonschema.ValidationError)
		collect = func(e *jsonschema.ValidationError) {
			if len(issues) >= 64 {
				return
			}
			code := "SCHEMA_INVALID"
			if strings.Contains(fmt.Sprintf("%T", e.ErrorKind), "AdditionalProperties") {
				code = "UNKNOWN_FIELD"
			}
			issues = append(issues, Issue{"schema", code, "The document does not match its schema."})
			for _, cause := range e.Causes {
				collect(cause)
			}
		}
		if validation, ok := err.(*jsonschema.ValidationError); ok {
			collect(validation)
		} else {
			issues = append(issues, Issue{"schema", "SCHEMA_INVALID", "Schema validation failed."})
		}
		return issues
	}
	if name == "catalog-v2" {
		projected, err := validateCatalogV2(value)
		if err != nil {
			return []Issue{{"semantic", "CATALOG_INVALID", err.Error()}}
		}
		return semantic("catalog", object(projected), nil)
	}
	if name == "local-state" && fmt.Sprint(object(catalog)["schemaVersion"]) == "2" {
		var err error
		catalog, err = validateCatalogV2(catalog)
		if err != nil {
			return []Issue{{"semantic", "CATALOG_INVALID", err.Error()}}
		}
	}
	return semantic(name, object(value), catalog)
}
func (v *Validator) Check(name string, value any, catalog any) error {
	issues := v.Validate(name, value, catalog)
	for _, issue := range issues {
		if issue.Code == "UNKNOWN_FIELD" {
			return Fail(issue.Code, issue.Message)
		}
	}
	if len(issues) > 0 {
		return Fail(issues[0].Code, issues[0].Message)
	}
	return nil
}
func (v *Validator) CheckBytes(name string, data []byte, catalog any) (any, error) {
	value, err := Parse(data)
	if err != nil {
		return nil, err
	}
	if err = v.Check(name, value, catalog); err != nil {
		return nil, err
	}
	return value, nil
}
func (v *Validator) CheckTyped(name string, value any, catalog any) error {
	data, err := json.Marshal(value)
	if err != nil {
		return Fail("SCHEMA_INVALID", "The document is not JSON serializable.")
	}
	_, err = v.CheckBytes(name, data, catalog)
	return err
}

func object(value any) map[string]any {
	if value == nil {
		return nil
	}
	result, _ := value.(map[string]any)
	return result
}
func array(value any) []any { result, _ := value.([]any); return result }
func str(value any) string  { result, _ := value.(string); return result }
func number(value any) float64 {
	if n, ok := value.(json.Number); ok {
		f, _ := n.Float64()
		return f
	}
	f, _ := value.(float64)
	return f
}
func Fold(value string) string { return norm.NFC.String(cases.Fold().String(norm.NFC.String(value))) }

var deviceName = regexp.MustCompile(`(?i)^(con|prn|aux|nul|com[1-9¹²³]|lpt[1-9¹²³])(?:\.|$)`)

func PortableName(value string) error {
	if value == "" || !norm.NFC.IsNormalString(value) || len(value) > 255 || len(utf16.Encode([]rune(value))) > 255 || value == "." || value == ".." || strings.HasSuffix(value, ".") || strings.HasSuffix(value, " ") || deviceName.MatchString(value) || Fold(value) == ".git" || Fold(value) == ".warigari" {
		return Fail("PATH_INVALID", "A directory name is not portable.")
	}
	for _, r := range value {
		if r < 32 || (r >= 127 && r <= 159) || strings.ContainsRune(`/\:<>"|?*`, r) {
			return Fail("PATH_INVALID", "A directory name contains a forbidden character.")
		}
	}
	return nil
}
func rootKey(value string) string {
	if (len(value) > 2 && value[1] == ':' && (value[2] == '/' || value[2] == '\\')) || strings.HasPrefix(value, `\\`) {
		return "windows:" + Fold(strings.TrimSuffix(path.Clean(strings.ReplaceAll(value, `\`, "/")), "/"))
	}
	return "posix:" + strings.TrimSuffix(path.Clean(value), "/")
}

func semantic(name string, doc map[string]any, catalog any) []Issue {
	issues := []Issue{}
	add := func(code, message string) { issues = append(issues, Issue{"semantic", code, message}) }
	unique := func(values []string) {
		seen := map[string]bool{}
		for _, value := range values {
			if seen[value] {
				add("CATALOG_INVALID", "Duplicate typed IDs are not allowed.")
			}
			seen[value] = true
		}
	}
	switch name {
	case "request":
		if doc["command"] == "plan.resolve" {
			seen := map[string]bool{}
			for _, entry := range array(object(doc["arguments"])["resolutions"]) {
				id := str(object(entry)["conflictId"])
				if seen[id] {
					add("INVALID_ARGUMENT", "Each conflict ID requires exactly one explicit decision.")
				}
				seen[id] = true
			}
		}
	case "catalog":
		ids := []string{}
		for _, entry := range array(doc["workspaces"]) {
			w := object(entry)
			ids = append(ids, str(w["id"]))
			if strings.TrimSpace(str(w["name"])) == "" {
				add("CATALOG_INVALID", "Workspace names cannot be blank.")
			}
			categories := map[string]map[string]any{}
			siblings := map[string]bool{}
			for _, entry := range array(w["categories"]) {
				c := object(entry)
				categories[str(c["id"])] = c
			}
			reserve := func(parent, name string) {
				if err := PortableName(name); err != nil {
					add("PATH_INVALID", err.Error())
				}
				key := parent + "\x00" + Fold(name)
				if siblings[key] {
					add("NAME_CONFLICT", "Category and repository sibling names must be distinct.")
				}
				siblings[key] = true
			}
			for _, entry := range array(w["categories"]) {
				c := object(entry)
				id := str(c["id"])
				ids = append(ids, id)
				parent := str(c["parentId"])
				if parent != "" && categories[parent] == nil {
					add("CATALOG_INVALID", "The parent is not in this workspace.")
				}
				reserve(parent, str(c["name"]))
			}
			complete := map[string]bool{}
			for id := range categories {
				chain := map[string]bool{}
				for current := id; current != "" && !complete[current]; current = str(categories[current]["parentId"]) {
					if chain[current] {
						add("CATALOG_INVALID", "Category ancestry contains a cycle.")
						break
					}
					chain[current] = true
				}
				for id := range chain {
					complete[id] = true
				}
			}
			for _, entry := range array(w["repositories"]) {
				r := object(entry)
				ids = append(ids, str(r["id"]))
				parent := str(r["categoryId"])
				if parent != "" && categories[parent] == nil {
					add("CATALOG_INVALID", "The repository category is not in this workspace.")
				}
				reserve(parent, str(r["directoryName"]))
			}
			for _, entry := range array(object(w["scan"])["defaultExclusionsDisabled"]) {
				if Fold(str(entry)) == ".git" || Fold(str(entry)) == ".warigari" {
					add("PATH_INVALID", "Internal discovery exclusions cannot be disabled.")
				}
			}
		}
		unique(ids)
	case "local-state":
		type bindingKey struct {
			workspaceID string
			kind        string
			entityID    string
		}
		catalogBindings := map[bindingKey]struct{}{}
		entityLists := [...]struct{ kind, field string }{
			{"category", "categories"},
			{"repository", "repositories"},
		}
		for _, entry := range array(object(catalog)["workspaces"]) {
			w := object(entry)
			workspaceID := str(w["id"])
			for _, list := range entityLists {
				for _, entity := range array(w[list.field]) {
					key := bindingKey{workspaceID, list.kind, str(object(entity)["id"])}
					catalogBindings[key] = struct{}{}
				}
			}
		}
		ids := []string{}
		keys := []string{}
		activeFound := doc["activeWorkspaceId"] == nil
		for _, entry := range array(doc["workspaces"]) {
			w := object(entry)
			id := str(w["workspaceId"])
			ids = append(ids, id)
			if id == str(doc["activeWorkspaceId"]) {
				activeFound = true
			}
			key := rootKey(str(w["root"]))
			for _, other := range keys {
				if key == other || strings.HasPrefix(key, other+"/") || strings.HasPrefix(other, key+"/") {
					add("PATH_CONFLICT", "Local workspace roots overlap.")
				}
			}
			keys = append(keys, key)
			bindingIDs := []string{}
			paths := map[string]bool{}
			for _, entry := range array(w["bindings"]) {
				b := object(entry)
				bid := str(b["entityId"])
				bindingIDs = append(bindingIDs, bid)
				key := Fold(str(b["actualRelativePath"]))
				if paths[key] {
					add("PATH_CONFLICT", "Bindings cannot share a path.")
				}
				paths[key] = true
				kind := str(b["kind"])
				prefix := "repo_"
				if kind == "category" {
					prefix = "cat_"
				}
				if !strings.HasPrefix(bid, prefix) {
					add("CATALOG_INVALID", "The binding kind does not match the ID.")
				}
				if catalog != nil && b["orphaned"] != true {
					if _, found := catalogBindings[bindingKey{id, kind, bid}]; !found {
						add("CATALOG_INVALID", "A non-orphan binding is missing from its workspace.")
					}
				}
			}
			unique(bindingIDs)
		}
		unique(ids)
		if !activeFound {
			add("CATALOG_INVALID", "The active workspace has no local settings.")
		}
	case "plan":
		ids := []string{}
		actions := map[string]map[string]any{}
		conflicts := []string{}
		for _, entry := range array(doc["actions"]) {
			a := object(entry)
			id := str(a["id"])
			ids = append(ids, id)
			actions[id] = a
		}
		unique(ids)
		for _, entry := range array(doc["conflicts"]) {
			conflicts = append(conflicts, str(object(entry)["id"]))
		}
		unique(conflicts)
		visited, visiting := map[string]bool{}, map[string]bool{}
		var visit func(string)
		visit = func(id string) {
			if visiting[id] {
				add("CATALOG_INVALID", "Action dependencies contain a cycle.")
				return
			}
			if visited[id] {
				return
			}
			visiting[id] = true
			for _, dep := range array(actions[id]["dependsOn"]) {
				next := str(dep)
				if actions[next] == nil {
					add("CATALOG_INVALID", "An action dependency does not exist.")
				} else {
					visit(next)
				}
			}
			delete(visiting, id)
			visited[id] = true
		}
		for id := range actions {
			visit(id)
		}
		guards := map[string]map[string]bool{}
		for _, entry := range array(doc["preconditions"]) {
			g := object(entry)
			id := str(g["actionId"])
			if actions[id] == nil {
				add("CATALOG_INVALID", "A precondition has no action.")
			}
			if guards[id] == nil {
				guards[id] = map[string]bool{}
			}
			guards[id][str(g["kind"])] = true
		}
		needed := map[string][]string{"mkdir": {"destination-absent"}, "move": {"source-identity", "destination-absent"}, "bind": {"source-identity"}, "quarantine": {"source-identity"}, "purge": {"source-identity", "destination-absent"}, "clone": {"destination-absent"}, "restore": {"source-identity", "destination-absent"}, "git-pull": {"git-head"}, "git-push": {"git-head"}, "sync-upload": {"remote-head"}, "sync-download": {"remote-head"}}
		for id, a := range actions {
			kind := str(a["kind"])
			if (kind == "catalog-write" && a["targetRevision"] != doc["targetCatalogRevision"]) || (kind == "local-state-write" && a["targetStateRevision"] != doc["targetLocalStateRevision"]) {
				add("PLAN_STALE", "The action does not target the plan draft.")
			}
			for _, field := range []string{"path", "from", "to"} {
				if a[field] != nil {
					if doc["workspaceId"] == nil {
						add("INVALID_ARGUMENT", "Filesystem actions require a workspace.")
					}
					for _, part := range strings.Split(str(a[field]), "/") {
						if Fold(part) == ".git" || Fold(part) == ".warigari" {
							add("PATH_INVALID", "Action paths cannot enter administrative directories.")
						}
					}
				}
			}
			if kind == "move" && a["from"] == a["to"] {
				add("PATH_INVALID", "A move must change its path.")
			}
			removal := object(doc["removal"])
			if kind == "quarantine" && removal["policy"] != "quarantine" {
				add("USER_SELECTION_REQUIRED", "Quarantine requires explicit intent.")
			}
			if kind == "purge" && (removal["policy"] != "permanent-delete" || removal["acknowledgeRisk"] != true) {
				add("USER_SELECTION_REQUIRED", "Permanent deletion requires explicit intent and risk acknowledgment.")
			}
			for _, guard := range needed[kind] {
				if !guards[id][guard] {
					add("PRECONDITION_FAILED", "The action lacks a required guard.")
				}
			}
		}
	case "result":
		ids := []string{}
		for _, entry := range array(doc["items"]) {
			item := object(entry)
			ids = append(ids, str(item["entityId"]))
			if doc["ok"] == true && (item["status"] == "failed" || item["status"] == "cancelled") {
				add("PARTIAL_FAILURE", "A successful result hides failed work.")
			}
		}
		unique(ids)
		if doc["status"] == "partially-succeeded" {
			found := false
			for _, entry := range array(doc["errors"]) {
				if object(entry)["code"] == "PARTIAL_FAILURE" {
					found = true
				}
			}
			if !found {
				add("PARTIAL_FAILURE", "A partial batch needs PARTIAL_FAILURE.")
			}
		}
	case "operation":
		sequence := float64(0)
		observed, _ := time.Parse(time.RFC3339Nano, str(doc["startedAt"]))
		last := map[string]string{}
		for _, entry := range array(doc["entries"]) {
			e := object(entry)
			next := number(e["sequence"])
			at, _ := time.Parse(time.RFC3339Nano, str(e["observedAt"]))
			if next <= sequence || at.Before(observed) {
				add("CATALOG_INVALID", "Journal ordering is invalid.")
			}
			if e["state"] == "failed" && e["error"] == nil {
				add("CATALOG_INVALID", "A failed action needs a diagnostic.")
			}
			sequence = next
			observed = at
			last[str(e["actionId"])] = str(e["state"])
		}
		if doc["finishedAt"] != nil {
			finished, _ := time.Parse(time.RFC3339Nano, str(doc["finishedAt"]))
			if finished.Before(observed) {
				add("CATALOG_INVALID", "Completion precedes recorded work.")
			}
		}
		if doc["state"] == "succeeded" {
			for _, state := range last {
				if state != "succeeded" && state != "skipped" {
					add("CATALOG_INVALID", "Successful work cannot hide unfinished actions.")
				}
			}
		} else if doc["state"] != "running" && len(array(doc["errors"])) == 0 {
			add("CATALOG_INVALID", "An unsuccessful operation needs a diagnostic.")
		}
	case "quarantine-receipt":
		if len(array(doc["riskReasons"])) > 0 && doc["riskAcknowledged"] != true {
			add("USER_SELECTION_REQUIRED", "Risky removal needs explicit acknowledgment.")
		}
	case "git-status":
		if (doc["incoming"] == nil) != (doc["outgoing"] == nil) {
			add("CATALOG_INVALID", "Commit counts must both be known or unknown.")
		}
	}
	return issues
}
