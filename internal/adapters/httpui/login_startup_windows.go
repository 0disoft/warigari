package httpui

import (
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
	"unicode/utf16"
)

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
	for _, unit := range utf16.Encode([]rune(loginTaskScript)) {
		payload = binary.LittleEndian.AppendUint16(payload, unit)
	}
	cmd := exec.CommandContext(ctx, program, "-NoProfile", "-NonInteractive", "-EncodedCommand", base64.StdEncoding.EncodeToString(payload))
	cmd.Env = append(os.Environ(), "WARIGARI_STARTUP_PROBE_TARGET="+target)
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
$users = @($identity.User.Value, $identity.Name, ($identity.Name -split '\\')[-1])
$target = $env:WARIGARI_STARTUP_PROBE_TARGET
$folder = Split-Path -LiteralPath $target
$launcher = Join-Path $folder 'LaunchAtSignIn.vbs'
$wscript = Join-Path $env:SystemRoot 'System32\wscript.exe'
$taskMatches = foreach ($task in Get-ScheduledTask) {
    if ($task.Principal.LogonType -ne 'Interactive' -or $task.Principal.UserId -notin $users) { continue }
    $logons = @($task.Triggers | Where-Object {
        $_.CimClass.CimClassName -eq 'MSFT_TaskLogonTrigger' -and (!$_.UserId -or $_.UserId -in $users)
    })
    if (!$logons.Count) { continue }

    foreach ($action in $task.Actions) {
        if (!$action.Execute) { continue }
        $exe = [Environment]::ExpandEnvironmentVariables($action.Execute.Trim('"'))
        $arguments = [Environment]::ExpandEnvironmentVariables([string]$action.Arguments).Trim()
        $direct = $exe -eq $target -and $arguments -match '^ui\s+--no-open$'
        $expected = '//B //Nologo "' + $launcher + '"'
        # Recognize the local windowless launcher by its exact operation. Never run launcher scripts here.
        $wrapped = $false
        if ($exe -eq $wscript -and $arguments -eq $expected -and
            (Test-Path -LiteralPath $launcher -PathType Leaf)) {
            $file = Get-Item -LiteralPath $launcher
            if ($file.Length -le 1024 -and !$file.LinkType -and (Split-Path -Leaf $target) -eq 'warigari.exe') {
                $lines = @((Get-Content -LiteralPath $launcher) | ForEach-Object { $_.Trim() } | Where-Object { $_ })
                $signature = @(
                    'Option Explicit',
                    'Dim shell, files, exe, result',
                    'Set shell = CreateObject("WScript.Shell")',
                    'Set files = CreateObject("Scripting.FileSystemObject")',
                    'exe = files.BuildPath(files.GetParentFolderName(WScript.ScriptFullName), "warigari.exe")',
                    'shell.CurrentDirectory = files.GetParentFolderName(exe)',
                    'result = shell.Run("""" & exe & """ ui --no-open", 0, True)',
                    'WScript.Quit result'
                )
                $wrapped = ($lines -join [char]10) -ceq ($signature -join [char]10)
            }
        }
        if ($direct -or $wrapped) {
            @{
                name = $task.TaskPath + $task.TaskName
                enabled = $task.Settings.Enabled -and $task.State -ne 'Disabled' -and
                    @($logons | Where-Object Enabled).Count -gt 0
            }
            break
        }
    }
}
ConvertTo-Json -InputObject @($taskMatches) -Compress
`
