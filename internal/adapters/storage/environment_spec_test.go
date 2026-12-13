package storage

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEnvironmentSpecSetupAndConflicts(t *testing.T) {
	s, dir, ws, id, _ := handoffFixture(t)
	ctx := t.Context()
	tools := environmentFixtureTools()
	_, err := s.SaveEnvironment(ctx, ws, id, []string{"node@22.14.0"}, []string{"KEY=value"})
	requireCode(t, err, "INVALID_ARGUMENT")
	_, err = s.SaveEnvironment(ctx, ws, id, []string{"node@22.14.0"}, []string{"PROJECT_TOKEN"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.SaveEnvironment(ctx, ws, id, []string{"node@18.20.0"}, nil)
	requireCode(t, err, "PATH_CONFLICT")
	plan, err := s.PlanSetup(ctx, SetupInput{Workspace: ws, Mode: "all"}, tools)
	if err != nil || plan.Approval != "runtime" || plan.Tools[0].Version != "22.14.0" || len(plan.Credentials) != 1 || plan.Credentials[0].Name != "PROJECT_TOKEN" {
		t.Fatalf("%+v %v", plan, err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".node-version"), []byte("18.20.0"), 0600); err != nil {
		t.Fatal(err)
	}
	r, err := s.Environment(ctx, ws, EnvironmentOptions{IDs: []string{id}}, tools)
	if err != nil || len(r.Groups) != 1 || r.Groups[0].State != "conflict" || r.Ready != 0 {
		t.Fatalf("%+v %v", r, err)
	}
	if err := s.Validator.CheckTyped("environment", r, nil); err != nil {
		t.Fatal(err)
	}
	for _, raw := range []string{
		`{"schemaVersion":2,"tools":{},"requiredCredentials":[]}`,
		`{"schemaVersion":1,"tools":{"node":"20.1.0","node":"22.3.4"},"requiredCredentials":[]}`,
		`{"schemaVersion":1,"tools":{"custom":"1.2.3"},"requiredCredentials":[]}`,
		`{"schemaVersion":1,"tools":{},"requiredCredentials":[],"env":{"TOKEN":"test"}}`,
	} {
		if _, err := parseSpec([]byte(raw)); err == nil {
			t.Fatal("accepted invalid specification")
		}
	}
}
