package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
	"warigari"
	"warigari/internal/application"
)

type forbiddenReader struct{}

func (forbiddenReader) Read([]byte) (int, error) { panic("Unexpected stdin read") }

type unavailableWriter struct{}

func (unavailableWriter) Write([]byte) (int, error) {
	return 0, errors.New("private output diagnostic")
}
func TestAutomationNeverReadsUnrequestedInputAndCorrelatesErrors(t *testing.T) {
	id := application.ID("req")
	for _, args := range [][]string{
		{"--request-id", id, "version", "--unknown-secret=hidden", "--json"},
		{"version", "--request-id", id, "--yes", "--json"},
		{"category", "remove", "cat_00000000-0000-4000-8000-000000000001", "--request-id", id, "--yes", "--json", "--non-interactive=false"},
		{"auth", "login", "--request-id", id, "--json"},
		{"request", "--file", "-", "--request-id", id, "--json"},
		{"__complete", "sync", "", "--request-id", id, "--json"},
	} {
		var out, diagnostic bytes.Buffer
		code := Execute(context.Background(), args, forbiddenReader{}, &out, &diagnostic, application.New())
		var result application.Result
		if json.Unmarshal(out.Bytes(), &result) != nil || result.OK || code != result.ExitCode() || (args[0] != "__complete" && result.RequestID != id) {
			t.Fatal(args, code, out.String())
		}
		if strings.Contains(out.String(), "hidden") || strings.Contains(diagnostic.String(), "hidden") {
			t.Fatal("raw flag leaked")
		}
	}
}
func TestNonTerminalLoginCannotStartAnInteractiveFlow(t *testing.T) {
	var out, diagnostic bytes.Buffer
	code := Execute(context.Background(), []string{"auth", "login"}, forbiddenReader{}, &out, &diagnostic, application.New())
	if code != 4 || out.Len() != 0 || !strings.Contains(diagnostic.String(), "AUTH_REQUIRED") {
		t.Fatal(code, out.String(), diagnostic.String())
	}
}
func TestOutputFailureAndCancellationMatchReportedOutcome(t *testing.T) {
	var diagnostic bytes.Buffer
	code := Execute(context.Background(), []string{"version", "--json"}, forbiddenReader{}, unavailableWriter{}, &diagnostic, application.New())
	if code != 5 || strings.Contains(diagnostic.String(), "private output") {
		t.Fatal(code, diagnostic.String())
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	var out bytes.Buffer
	code = Execute(ctx, []string{"version", "--json"}, forbiddenReader{}, &out, io.Discard, application.New())
	var result application.Result
	_ = json.Unmarshal(out.Bytes(), &result)
	if code != 130 || result.Status != "cancelled" || result.ExitCode() != code {
		t.Fatal(code, out.String())
	}
}
func TestEveryErrorAndStatusHasTheDocumentedExitPrecedence(t *testing.T) {
	var catalog struct {
		Errors []struct {
			Code     string
			ExitCode int
		}
	}
	raw, _ := json.Marshal(warigari.Contracts()["errors"])
	_ = json.Unmarshal(raw, &catalog)
	for _, entry := range catalog.Errors {
		r := application.Failure(application.ID("req"), entry.Code, "Fixture failure.")
		if r.ExitCode() != entry.ExitCode {
			t.Fatal(entry.Code, r.ExitCode(), entry.ExitCode)
		}
		r.Status = "partially-succeeded"
		if r.ExitCode() != 6 {
			t.Fatal(entry.Code, "partial precedence")
		}
		r.Status = "interrupted"
		if r.ExitCode() != 130 {
			t.Fatal(entry.Code, "interruption precedence")
		}
		r.Status = "cancelled"
		if r.ExitCode() != 130 {
			t.Fatal(entry.Code, "cancel precedence")
		}
	}
}

func TestBrokenReadinessOutputStopsTheForegroundServer(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	var diagnostic bytes.Buffer
	code := Execute(ctx, []string{"ui", "--no-open", "--json", "--non-interactive"}, forbiddenReader{}, unavailableWriter{}, &diagnostic, application.New())
	if code != 5 || ctx.Err() != nil {
		t.Fatal("Output failure must stop the server before the caller's timeout", code, diagnostic.String())
	}
}
func TestBrokenRawCompletionOutputUsesIOExit(t *testing.T) {
	var diagnostic bytes.Buffer
	code := Execute(context.Background(), []string{"completion", "bash"}, forbiddenReader{}, unavailableWriter{}, &diagnostic, application.New())
	if code != 5 || strings.Contains(diagnostic.String(), "private output") {
		t.Fatal(code, diagnostic.String())
	}
}
