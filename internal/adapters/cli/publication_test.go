package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"slices"
	"testing"

	"warigari/internal/application"
)

func TestPublishMetadataFlags(t *testing.T) {
	t.Setenv("WARIGARI_DATA_DIR", t.TempDir())
	base := []string{"repo", "publish", "--workspace", "ws_00000000-0000-4000-8000-000000000001", "--path", "Ideas/example", "--name", "example", "--plan", "--json"}
	for _, tc := range []struct {
		name  string
		flags []string
		code  string
	}{
		{"missing", nil, "INVALID_ARGUMENT"},
		{"missing topic", []string{"--description", "An example", "--homepage", "https://example.org"}, "INVALID_ARGUMENT"},
		{"mixed", []string{"--skip-metadata", "--topic", "cli"}, "INVALID_ARGUMENT"},
		{"metadata", []string{"--description", "An example", "--homepage", "https://example.org", "--topic", "cli", "--topic", "developer-tools"}, "RESOURCE_NOT_FOUND"},
		{"skip", []string{"--skip-metadata"}, "RESOURCE_NOT_FOUND"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var output bytes.Buffer
			args := append(slices.Clone(base), tc.flags...)
			Execute(t.Context(), args, forbiddenReader{}, &output, io.Discard, application.New())
			var result application.Result
			if err := json.Unmarshal(output.Bytes(), &result); err != nil || result.OK || len(result.Errors) != 1 || result.Errors[0].Code != tc.code {
				t.Fatalf("unexpected publication result: %s", &output)
			}
		})
	}
}
