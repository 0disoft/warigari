package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"testing"

	"warigari/internal/adapters/storage"
	"warigari/internal/application"
)

func TestWorkspaceBundleCLIConfirmationAndScope(t *testing.T) {
	temporary := t.TempDir()
	data := filepath.Join(temporary, "state")
	t.Setenv("WARIGARI_DATA_DIR", data)
	source := filepath.Join("..", "..", "..", "contracts", "examples", "workspace-bundle.json")
	run := func(args ...string) (application.Result, []byte) {
		t.Helper()
		var output bytes.Buffer
		status := Execute(t.Context(), append(args, "--json"), bytes.NewReader(nil), &output, io.Discard, application.New())
		var result application.Result
		if err := json.Unmarshal(output.Bytes(), &result); err != nil || status != result.ExitCode() {
			t.Fatalf("invalid response for %v: %s", args, output.Bytes())
		}
		return result, output.Bytes()
	}

	result, raw := run("workspace", "bundle-import", source)
	var preview struct {
		Data storage.WorkspaceBundleReview `json:"data"`
	}
	if err := json.Unmarshal(raw, &preview); err != nil || !result.OK || result.Status != "planned" || preview.Data.Review == "" {
		t.Fatalf("bundle preview = %s", raw)
	}
	if _, err := os.Stat(data); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("preview initialized local storage: %v", err)
	}
	if result, _ := run("workspace", "bundle-import", source, "--expect-review", preview.Data.Review); result.OK ||
		len(result.Errors) != 1 || result.Errors[0].Code != "USER_SELECTION_REQUIRED" {
		t.Fatalf("apply without confirmation was not blocked: %+v", result)
	}
	if result, raw := run("workspace", "bundle-import", source, "--expect-review", preview.Data.Review, "--yes"); !result.OK {
		t.Fatalf("confirmed bundle apply = %s", raw)
	}
	output := filepath.Join(temporary, "export.json")
	if result, raw := run("workspace", "bundle-export", "--workspace", preview.Data.WorkspaceID, "--output", output); !result.OK {
		t.Fatalf("bundle export = %s", raw)
	}
	if _, err := os.Stat(output); err != nil {
		t.Fatalf("bundle export file was not written: %v", err)
	}
}
