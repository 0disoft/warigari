package httpui

import (
	"context"
	"crypto/sha256"
	_ "embed"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
)

//go:embed windows_login_launcher.vbs
var windowsLoginLauncher string

//go:embed windows_login_task_match.ps1
var windowsLoginTaskMatch string

func readLoginStartup(ctx context.Context) loginStartupStatus {
	const source = "windows-tasks"
	fallback := loginStartupStatus{Source: source, State: "unavailable"}
	target, err := os.Executable()
	if err != nil {
		return fallback
	}
	systemRoot := os.Getenv("SystemRoot")
	if !filepath.IsAbs(systemRoot) {
		return fallback
	}
	program := filepath.Join(systemRoot, "System32", "WindowsPowerShell", "v1.0", "powershell.exe")
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	var payload []byte
	for _, unit := range utf16.Encode([]rune(windowsLoginTaskMatch + loginTaskScript)) {
		payload = binary.LittleEndian.AppendUint16(payload, unit)
	}
	cmd := exec.CommandContext(ctx, program, "-NoProfile", "-NonInteractive", "-EncodedCommand", base64.StdEncoding.EncodeToString(payload))
	launcher := strings.TrimSpace(strings.ReplaceAll(windowsLoginLauncher, "\r\n", "\n"))
	digest := sha256.Sum256([]byte(launcher))
	cmd.Env = append(os.Environ(), "WARIGARI_STARTUP_PROBE_TARGET="+target,
		"WARIGARI_STARTUP_PROBE_LAUNCHER_SHA256="+hex.EncodeToString(digest[:]))
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	raw, err := cmd.Output()
	var entries []loginStartupEntry
	if err != nil || json.Unmarshal(raw, &entries) != nil {
		return fallback
	}
	return summarizeLoginStartup(source, entries)
}

const loginTaskScript = `
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
$identity = [Security.Principal.WindowsIdentity]::GetCurrent()
$taskMatches = Find-WarigariLogonTasks $env:WARIGARI_STARTUP_PROBE_TARGET $env:WARIGARI_STARTUP_PROBE_LAUNCHER_SHA256 $identity
$entries = foreach ($match in $taskMatches) {
    if ($match.Kind -ne 'unrecognized') {
        @{
            name = $match.Task.TaskPath + $match.Task.TaskName
            enabled = $match.Enabled
        }
    }
}
ConvertTo-Json -InputObject @($entries) -Compress
`
