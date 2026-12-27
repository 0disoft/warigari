package updates

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"warigari/internal/domain"
)

func TestInspectExecutableFailureCauses(t *testing.T) {
	path, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(t.Context())
	cancel()
	expired, stop := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer stop()
	for _, tc := range []struct {
		name       string
		ctx        context.Context
		path, code string
	}{
		{"cancelled", cancelled, path, "CANCELLED"},
		{"deadline", expired, path, "IO_FAILED"},
		{"missing", t.Context(), filepath.Join(t.TempDir(), "missing"), "IO_FAILED"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := InspectExecutable(tc.ctx, tc.path)
			var fault *domain.Fault
			if got != (Executable{}) || !errors.As(err, &fault) || fault.Code != tc.code {
				t.Fatalf("expected %s and no executable, got %+v, %v", tc.code, got, err)
			}
		})
	}
}

func TestInspectExecutableRejectsMalformedOutput(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires a POSIX shell fixture")
	}
	path := filepath.Join(t.TempDir(), "invalid")
	if err := os.WriteFile(path, []byte("#!/bin/sh\necho invalid\n"), 0700); err != nil {
		t.Fatal(err)
	}
	_, err := InspectExecutable(t.Context(), path)
	var fault *domain.Fault
	if !errors.As(err, &fault) || fault.Code != "SCHEMA_INVALID" {
		t.Fatalf("expected invalid verification output, got %v", err)
	}
}
