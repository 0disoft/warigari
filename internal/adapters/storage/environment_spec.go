package storage

import (
	"context"
	"encoding/json"
	"os"
	"slices"
	"strings"

	"warigari/internal/domain"
)

const environmentFile = ".warigari-environment.json"

type EnvironmentSpec struct {
	Version int               `json:"schemaVersion"`
	Tools   map[string]string `json:"tools"`
	Names   []string          `json:"requiredCredentials"`
}

func parseSpec(data []byte) (EnvironmentSpec, error) {
	var spec EnvironmentSpec
	validator, err := domain.DefaultValidator()
	if err != nil {
		return spec, err
	}
	if _, err := validator.CheckBytes("environment-spec", data, nil); err != nil {
		return spec, err
	}
	if err := json.Unmarshal(data, &spec); err != nil {
		return spec, err
	}
	for _, v := range spec.Tools {
		if !exactVersion(v) {
			return spec, domain.Fail("INVALID_ARGUMENT", "Choose a numeric release version.")
		}
	}
	return spec, nil
}

func (check projectToolCheck) spec(source *ProjectToolSource, data []byte, env *ProjectEnvironment) {
	spec, err := parseSpec(data)
	if err != nil {
		source.State = "review"
		return
	}
	source.State = "declared"
	env.Names = spec.Names
	for _, tool := range []string{"node", "python", "go", "bun"} {
		if v, ok := spec.Tools[tool]; ok && !check.addDeclaration(source, tool, []string{v}) {
			source.State = "review"
		}
	}
}

// Save only explicit selections. Never copy ambient credentials or overwrite an existing project file.
func (s *Store) SaveEnvironment(ctx context.Context, ws, id string, versions, names []string) (EnvironmentSpec, error) {
	spec := EnvironmentSpec{Version: 1, Tools: map[string]string{}, Names: append([]string{}, names...)}
	slices.Sort(spec.Names)
	for _, choice := range versions {
		name, v, ok := strings.Cut(choice, "@")
		if !ok || spec.Tools[name] != "" {
			return spec, domain.Fail("INVALID_ARGUMENT", "Choose one exact version per runtime.")
		}
		spec.Tools[name] = v
	}
	if len(names)+len(versions) == 0 {
		return spec, domain.Fail("INVALID_ARGUMENT", "Select runtime versions or credential names.")
	}
	data, err := json.MarshalIndent(spec, "", "  ")
	if err != nil {
		return spec, err
	}
	if _, err := parseSpec(data); err != nil {
		return spec, domain.Fail("INVALID_ARGUMENT", "Use supported exact versions and credential names only.")
	}
	path, err := s.RepositoryDirectory(ctx, ws, id)
	if err != nil {
		return spec, err
	}
	root, err := os.OpenRoot(path)
	if err != nil {
		return spec, err
	}
	defer root.Close()
	current, err := s.RepositoryDirectory(ctx, ws, id)
	if err != nil {
		return spec, err
	}
	before, e1 := root.Stat(".")
	after, e2 := os.Stat(current)
	if e1 != nil || e2 != nil || !os.SameFile(before, after) {
		return spec, domain.Fail("PLAN_STALE", "The checkout changed.")
	}
	f, err := root.OpenFile(environmentFile, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return spec, domain.Fail("PATH_CONFLICT", "Cannot create .warigari-environment.json. Existing files are preserved.")
	}
	_, err = f.Write(append(data, '\n'))
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		return spec, domain.Fail("IO_FAILED", "Check the incomplete project specification.")
	}
	return spec, nil
}
