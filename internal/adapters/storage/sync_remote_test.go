package storage

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"warigari/internal/domain"
)

func TestCatalogReadersDistinguishMissingEmptyAndExecutableFiles(t *testing.T) {
	ctx := t.Context()
	repo := t.TempDir()
	initRepository(t, repo)
	s, _ := syncDevice(t, &syncFixture{Catalog: repo})
	cache := filepath.Join(t.TempDir(), "cache")
	connection := domain.Sync{Repository: domain.GitHub{Host: "github.com", Owner: "developer", Name: "catalog"}, Branch: "main"}
	commit := func() string {
		gitFixture(t, repo, "-c", "user.name=Fixture", "-c", "user.email=test@example.invalid", "commit", "--allow-empty", "-m", "catalog")
		return gitFixture(t, repo, "rev-parse", "HEAD")
	}
	head := commit()
	got, _, present, err := s.observeCatalog(ctx, cache, connection, "")
	if err != nil || present || got != head {
		t.Fatalf("missing catalog: head=%q present=%v err=%v", got, present, err)
	}
	if profiles, err := s.readCatalogProfiles(ctx, cache, head); err != nil || profiles != nil {
		t.Fatalf("missing profiles: %+v, %v", profiles, err)
	}
	if doc, err := s.readCatalogGitLab(ctx, cache, head); err != nil || doc.Entries == nil || len(doc.Entries) != 0 {
		t.Fatalf("missing mappings: %+v, %v", doc, err)
	}
	for _, name := range []string{"catalog.json", catalogProfilesFile, catalogGitLabFile} {
		if err := os.WriteFile(filepath.Join(repo, name), nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, mode := range []string{"-x", "+x"} {
		gitFixture(t, repo, "add", "--chmod="+mode, "catalog.json", catalogProfilesFile, catalogGitLabFile)
		head = commit()
		_, _, _, catalogErr := s.observeCatalog(ctx, cache, connection, "")
		_, profileErr := s.readCatalogProfiles(ctx, cache, head)
		_, mappingErr := s.readCatalogGitLab(ctx, cache, head)
		for name, err := range map[string]error{"catalog": catalogErr, "profiles": profileErr, "mappings": mappingErr} {
			if err == nil || strings.Contains(err.Error(), "non-executable") != (mode == "+x") {
				t.Fatalf("%s mode %s: unexpected error %v", name, mode, err)
			}
			if mode == "+x" {
				requireCode(t, err, "SCHEMA_INVALID")
			}
		}
	}
}
