package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"warigari/internal/application"
)

func TestJSONResultsAndErrors(t *testing.T) {
	for _, test := range []struct {
		name string
		args []string
		exit int
	}{
		{"version", []string{"version", "--json"}, 0},
		{"version flag", []string{"--version", "--json"}, 0},
		{"help", []string{"--help", "--json"}, 0},
		{"schema", []string{"schema", "--json"}, 0},
		{"unknown", []string{"not-a-command", "--json"}, 2},
		{"upgrade needs confirmation", []string{"upgrade", "--json"}, 3},
		{"flag", []string{"version", "--bogus", "--json"}, 2},
		{"argument", []string{"version", "extra", "--json"}, 2},
		{"port", []string{"ui", "--no-open", "--port=-1", "--json"}, 2},
		{"noninteractive UI", []string{"ui", "--non-interactive", "--json"}, 3},
		{"completion", []string{"completion", "bash", "--json"}, 0},
	} {
		t.Run(test.name, func(t *testing.T) {
			var out, errOut bytes.Buffer
			code := Execute(context.Background(), test.args, strings.NewReader(""), &out, &errOut, application.New())
			if code != test.exit {
				t.Fatalf("exit %d, expected %d", code, test.exit)
			}
			var result application.Result
			if json.Unmarshal(out.Bytes(), &result) != nil {
				t.Fatal("stdout is not one JSON envelope")
			}
			if result.ExitCode() != test.exit {
				t.Fatal("JSON result and process exit differ")
			}
		})
	}
}
