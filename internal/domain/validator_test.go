package domain

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEmbeddedCatalogReportsErrorsFromItsDeclaredVersion(t *testing.T) {
	validator, err := DefaultValidator()
	if err != nil {
		t.Fatal(err)
	}
	fixture := func(name string) map[string]any {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join("..", "..", "contracts", "examples", name+".json"))
		if err != nil {
			t.Fatal(err)
		}
		value, err := Parse(raw)
		if err != nil {
			t.Fatal(err)
		}
		return object(value)
	}
	for _, test := range []struct {
		schema, document, field string
	}{
		{"snapshot", "snapshot-local", "catalog"},
		{"snapshot", "snapshot-local", "syncBase"},
		{"sync-plan", "sync-plan-connect", "remote"},
		{"sync-plan", "sync-plan-connect", "target"},
	} {
		for _, catalogFile := range []string{"catalog-two-workspaces", "catalog-v2"} {
			t.Run(test.schema+"/"+test.field+"/"+catalogFile, func(t *testing.T) {
				document, catalog := fixture(test.document), fixture(catalogFile)
				document[test.field] = catalog
				if err := validator.Check(test.schema, document, nil); err != nil {
					t.Fatalf("valid embedded catalog rejected: %v", err)
				}
				workspace := object(array(catalog["workspaces"])[0])
				id := workspace["id"]
				workspace["id"] = "invalid"
				var fault *Fault
				if err := validator.Check(test.schema, document, nil); !errors.As(err, &fault) || fault.Code != "SCHEMA_INVALID" {
					t.Fatalf("invalid ID should report SCHEMA_INVALID, got %+v (%v)", fault, err)
				}
				workspace["id"] = id
				workspace["unknownField"] = true
				if err := validator.Check(test.schema, document, nil); !errors.As(err, &fault) || fault.Code != "UNKNOWN_FIELD" {
					t.Fatalf("unknown field should report UNKNOWN_FIELD, got %+v (%v)", fault, err)
				}
			})
		}
	}
}

func TestSharedContractCorpus(t *testing.T) {
	v, err := DefaultValidator()
	if err != nil {
		t.Fatal(err)
	}
	directory := filepath.Join("..", "..", "contracts", "examples")
	raw, err := os.ReadFile(filepath.Join(directory, "cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	var corpus struct {
		Cases []struct {
			Name, Schema, File                          string
			Valid                                       bool
			ExpectedLayer, ExpectedCode, ContextCatalog string
		}
	}
	if json.Unmarshal(raw, &corpus) != nil {
		t.Fatal("invalid corpus manifest")
	}
	for _, c := range corpus.Cases {
		t.Run(c.Name, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join(directory, c.File))
			if err != nil {
				t.Fatal(err)
			}
			value, err := Parse(raw)
			if err != nil {
				t.Fatal(err)
			}
			var catalog any
			if c.ContextCatalog != "" {
				raw, err := os.ReadFile(filepath.Join(directory, c.ContextCatalog))
				if err != nil {
					t.Fatal(err)
				}
				catalog, err = Parse(raw)
				if err != nil {
					t.Fatal(err)
				}
			}
			issues := v.Validate(c.Schema, value, catalog)
			if c.Valid {
				if len(issues) > 0 {
					t.Fatalf("valid example rejected: %+v", issues)
				}
				return
			}
			if len(issues) == 0 {
				t.Fatal("invalid example was accepted")
			}
			layer, code := c.ExpectedLayer == "", c.ExpectedCode == ""
			for _, issue := range issues {
				layer = layer || issue.Layer == c.ExpectedLayer
				code = code || issue.Code == c.ExpectedCode
			}
			if !layer || !code {
				t.Fatalf("unexpected rejection: %+v", issues)
			}
		})
	}
}

func TestLocalBindingCannotReferenceAnotherWorkspace(t *testing.T) {
	v, err := DefaultValidator()
	if err != nil {
		t.Fatal(err)
	}
	fixture := func(name string) any {
		t.Helper()
		data, err := os.ReadFile(filepath.Join("..", "..", "contracts", "examples", name))
		if err != nil {
			t.Fatal(err)
		}
		value, err := Parse(data)
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	catalog := fixture("catalog-two-workspaces.json")
	local := fixture("local-device-a.json")
	workspace := object(array(object(local)["workspaces"])[0])
	binding := object(array(workspace["bindings"])[0])
	binding["entityId"] = "repo_00000000-0000-4000-8000-000000000004"

	want := Issue{"semantic", "CATALOG_INVALID", "A non-orphan binding is missing from its workspace."}
	if issues := v.Validate("local-state", local, catalog); len(issues) != 1 || issues[0] != want {
		t.Fatalf("expected a workspace membership error, got %+v", issues)
	}
	binding["orphaned"] = true
	if err := v.Check("local-state", local, catalog); err != nil {
		t.Fatalf("retained orphan was rejected: %v", err)
	}
}

func TestLosslessJSONBoundary(t *testing.T) {
	for _, raw := range []string{`{"id":1,"\u0069d":2}`, `{"x":{"x":1,"x":2}}`, `"\ud800"`, `"\udc00"`, `{} {}`, strings.Repeat("[", MaxJSONDepth+1) + "0" + strings.Repeat("]", MaxJSONDepth+1), string([]byte{'"', 0xff, '"'})} {
		if _, err := Parse([]byte(raw)); err == nil {
			t.Fatalf("invalid encoding was accepted")
		}
	}
	for _, raw := range []string{`"\ud83d\ude80"`, `"\\ud800"`, `{"한글":"Café","empty":[]}`} {
		if _, err := Parse([]byte(raw)); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCanonicalCatalogAndStateHash(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "contracts", "examples", "catalog-two-workspaces.json"))
	if err != nil {
		t.Fatal(err)
	}
	var catalog Catalog
	if json.Unmarshal(raw, &catalog) != nil {
		t.Fatal("invalid fixture")
	}
	want := Hash(catalog.Canonical())
	catalog.Workspaces[0], catalog.Workspaces[1] = catalog.Workspaces[1], catalog.Workspaces[0]
	if Hash(catalog.Canonical()) != want {
		t.Fatal("canonical ordering is not stable")
	}
	state := Empty("device_00000000-0000-4000-8000-000000000001")
	revision := state.Local.Revision
	state.Refresh()
	if state.Local.Revision != revision {
		t.Fatal("local digest is self-referential")
	}
	canonical, err := Encode(catalog.Canonical())
	if err != nil {
		t.Fatal(err)
	}
	golden := filepath.Join("testdata", "catalog.canonical.json")
	bytes, err := os.ReadFile(golden)
	if err != nil {
		t.Fatal(err)
	}
	if string(bytes) != string(canonical) {
		t.Fatal("canonical catalog bytes changed")
	}
}

func TestCanonicalCatalogIsIndependentOfSource(t *testing.T) {
	source := benchmarkCatalog(2)
	w := &source.Workspaces[0]
	w.Categories = append(w.Categories, Category{ID: "child", ParentID: &w.Categories[0].ID, Name: "child"})
	w.Scan.Disabled = []string{"vendor", "dist"}
	w.Scan.Patterns = []string{"keep-order", "another"}
	w.Repositories[0].Tags = []string{"work", "tools"}
	before := Hash(source)
	copy := source.Canonical()
	cw := &copy.Workspaces[0]
	cw.Scan.Disabled[0] = "changed"
	cw.Scan.Patterns[0] = "changed"
	for i := range cw.Categories {
		if cw.Categories[i].ParentID != nil {
			*cw.Categories[i].ParentID = "changed"
		}
	}
	repo := &cw.Repositories[0]
	*repo.CategoryID = "changed"
	repo.GitHub.Owner = "changed"
	repo.Tags[0] = "changed"
	if Hash(source) != before {
		t.Fatal("canonical snapshot modified or shares writable fields with its source")
	}
}
