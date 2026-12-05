package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"slices"
	"strings"
	"testing"
	"warigari/internal/adapters/storage"
	"warigari/internal/application"
)

func TestVaultCLIDoesNotExposeSecretsInAutomation(t *testing.T) {
	for _, args := range [][]string{
		{"vault", "init", "--json"},
		{"vault", "import", "openai", "--from-env", "--json"},
		{"vault", "add", "SERVICE_TOKEN", "--from-env", "--json"},
		{"vault", "add", "SERVICE_TOKEN", "--yes", "--json"},
		{"vault", "update", "SERVICE_TOKEN", "--name", "NEW_TOKEN", "--json"},
		{"vault", "remove", "SERVICE_TOKEN", "--json"},
		{"vault", "run", "--json", "cloudflare", "--", "untrusted"},
		{"vault", "unlock", "--json"},
		{"vault", "upload", "--json"},
		{"vault", "merge", "--review", "test-review", "--json"},
		{"vault", "merge", "--yes", "--json"},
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

func TestVaultChildEnvironmentInjectsOnlyApprovedEntry(t *testing.T) {
	env := vaultChildEnvironment([]string{"PATH=test", "openai_api_key=global", "CLOUDFLARE_API_TOKEN=other", "OTHER_TOKEN=other", "service_token=stale"}, "SERVICE_TOKEN", []byte("fixture"), []string{"SERVICE_TOKEN", "OTHER_TOKEN"})
	if !slices.Equal(env, []string{"PATH=test", "SERVICE_TOKEN=fixture"}) {
		t.Fatal("child inherited credentials other than the selected vault entry")
	}
}

func TestConfirmedVaultAutomationReachesTheConfiguredStore(t *testing.T) {
	t.Setenv("WARIGARI_DATA_DIR", t.TempDir())
	for _, args := range [][]string{
		{"vault", "add", "SERVICE_TOKEN", "--from-env", "--yes", "--json"},
		{"vault", "update", "SERVICE_TOKEN", "--from-env", "--yes", "--json"},
		{"vault", "update", "SERVICE_TOKEN", "--name", "NEW_TOKEN", "--yes", "--json"},
		{"vault", "remove", "SERVICE_TOKEN", "--yes", "--json"},
		{"vault", "list", "--json"},
		{"vault", "merge-preview", "--json"},
		{"vault", "merge", "--review", "test-review", "--choose", "SERVICE_TOKEN=local", "--yes", "--json"},
	} {
		var output bytes.Buffer
		Execute(t.Context(), args, forbiddenReader{}, &output, io.Discard, application.New())
		var result application.Result
		if json.Unmarshal(output.Bytes(), &result) != nil || result.OK || len(result.Errors) != 1 ||
			!strings.Contains(result.Errors[0].Message, "Connect a private GitHub catalog") {
			t.Fatalf("expected %v to reach the isolated store without prompting", args)
		}
	}
}

func TestVaultRecoveryStdinAcceptsOneCode(t *testing.T) {
	code := storage.NewVaultRecoveryCode()
	defer clear(code)
	for _, end := range []string{"", "\n", "\r\n"} {
		value, err := readVaultRecoveryStdin(io.MultiReader(bytes.NewReader(code), strings.NewReader(end)))
		if err != nil || !bytes.Equal(value, code) {
			t.Fatal("a single recovery code was rejected")
		}
		clear(value)
	}
	if _, err := readVaultRecoveryStdin(io.MultiReader(bytes.NewReader(code), strings.NewReader("\nextra\n"))); err == nil {
		t.Fatal("accepted multiple lines of input")
	}
}
