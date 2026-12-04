package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"slices"
	"testing"
	"warigari/internal/application"
)

func TestVaultCLIDoesNotExposeSecretsInAutomation(t *testing.T) {
	for _, args := range [][]string{
		{"vault", "init", "--json"},
		{"vault", "import", "openai", "--from-env", "--json"},
		{"vault", "run", "--json", "cloudflare", "--", "untrusted"},
		{"vault", "unlock", "--json"},
		{"vault", "upload", "--json"},
		{"vault", "download", "--keep-backup", "--json"},
	} {
		var output bytes.Buffer
		Execute(context.Background(), args, forbiddenReader{}, &output, io.Discard, application.New())
		var result application.Result
		if err := json.Unmarshal(output.Bytes(), &result); err != nil || result.OK || len(result.Errors) != 1 ||
			result.Errors[0].Code != "USER_SELECTION_REQUIRED" {
			t.Fatalf("invalid result from %v: %s", args, &output)
		}
	}
}

func TestVaultChildEnvironmentInjectsOnlyApprovedProvider(t *testing.T) {
	env := vaultChildEnvironment([]string{"PATH=test", "openai_api_key=global", "CLOUDFLARE_API_TOKEN=other"}, "OPENAI_API_KEY", []byte("fixture"))
	if !slices.Equal(env, []string{"PATH=test", "OPENAI_API_KEY=fixture"}) {
		t.Fatal("child inherited credentials other than the selected vault entry")
	}
}
