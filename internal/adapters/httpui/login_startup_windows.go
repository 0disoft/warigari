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
		return withLoginTimeline(fallback, target, nil)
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
	var observations []struct {
		loginStartupEntry
		LastRunAt *time.Time `json:"lastRunAt"`
	}
	if err != nil || json.Unmarshal(raw, &observations) != nil {
		return withLoginTimeline(fallback, target, nil)
	}
	entries := make([]loginStartupEntry, len(observations))
	for index, observation := range observations {
		entries[index] = observation.loginStartupEntry
	}
	var lastRunAt *time.Time
	if len(observations) == 1 {
		lastRunAt = observations[0].LastRunAt
	}
	return withLoginTimeline(summarizeLoginStartup(source, entries), target, lastRunAt)
}

func withLoginTimeline(status loginStartupStatus, target string, lastRunAt *time.Time) loginStartupStatus {
	status.Timeline = readLoginTimeline(filepath.Dir(target), lastRunAt)
	return status
}

const loginTaskScript = `
$ErrorActionPreference = 'Stop'
$ProgressPreference = 'SilentlyContinue'
[Console]::OutputEncoding = [System.Text.UTF8Encoding]::new($false)
$identity = [Security.Principal.WindowsIdentity]::GetCurrent()
$taskMatches = Find-WarigariLogonTasks $env:WARIGARI_STARTUP_PROBE_TARGET $env:WARIGARI_STARTUP_PROBE_LAUNCHER_SHA256 $identity
$entries = foreach ($match in $taskMatches) {
    if ($match.Kind -ne 'unrecognized') {
        $entry = @{
            name = $match.Task.TaskPath + $match.Task.TaskName
            enabled = $match.Enabled
        }
        try {
            $info = Get-ScheduledTaskInfo -InputObject $match.Task
            if ($info.LastRunTime.Year -ge 2000) {
                $entry.lastRunAt = $info.LastRunTime.ToUniversalTime().ToString('o')
            }
        } catch {
            # A history read is optional. Keep reporting the task registration.
        }
        $entry
    }
}
ConvertTo-Json -InputObject @($entries) -Compress
`
