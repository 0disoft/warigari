function Get-WarigariLauncherDigest($Path) {
    $body = (Get-Content -Raw -LiteralPath $Path).Replace(([string][char]13 + [char]10), [string][char]10).Trim()
    $hash = [Security.Cryptography.SHA256]::Create()
    try {
        $bytes = [Text.Encoding]::UTF8.GetBytes($body)
        return [BitConverter]::ToString($hash.ComputeHash($bytes)).Replace('-', '').ToLowerInvariant()
    } finally {
        $hash.Dispose()
    }
}

function Get-WarigariLauncherKind($Path, $Digest) {
    if (!(Test-Path -LiteralPath $Path -PathType Leaf)) { return 'unrecognized' }
    $file = Get-Item -LiteralPath $Path -Force
    if (($file.Attributes -band [IO.FileAttributes]::ReparsePoint) -or $file.Length -gt 8192 -or !$file.Length) {
        return 'unrecognized'
    }
    if ($file.Length -le 1024) {
        $lines = @((Get-Content -LiteralPath $Path) | ForEach-Object { $_.Trim() } | Where-Object { $_ })
        $legacy = @(
            'Option Explicit',
            'Dim shell, files, exe, result',
            'Set shell = CreateObject("WScript.Shell")',
            'Set files = CreateObject("Scripting.FileSystemObject")',
            'exe = files.BuildPath(files.GetParentFolderName(WScript.ScriptFullName), "warigari.exe")',
            'shell.CurrentDirectory = files.GetParentFolderName(exe)',
            'result = shell.Run("""" & exe & """ ui --no-open", 0, True)',
            'WScript.Quit result'
        )
        if (($lines -join [char]10) -ceq ($legacy -join [char]10)) { return 'legacy' }
    }
    $installedDigest = Get-WarigariLauncherDigest $Path
    if ($installedDigest -ceq $Digest) { return 'current' }
    if ($installedDigest -ceq 'dad34016f1ed7ef5e806f3a5d6c3ee56eb2a4d1e14c893d7995b4dc1a4a9a843') {
        return 'previous'
    }
    return 'unrecognized'
}

function Find-WarigariLogonTasks($Target, $Digest, $Identity) {
    $users = @($Identity.User.Value, $Identity.Name, ($Identity.Name -split '\\')[-1])
    $folder = Split-Path -LiteralPath $Target
    $launcher = Join-Path $folder 'LaunchAtSignIn.vbs'
    $wscript = Join-Path $env:SystemRoot 'System32\wscript.exe'
    $expected = '//B //Nologo "' + $launcher + '"'
    foreach ($task in Get-ScheduledTask) {
        if ($task.Principal.LogonType -ne 'Interactive' -or $task.Principal.UserId -notin $users) { continue }
        $logons = @($task.Triggers | Where-Object {
            $_.CimClass.CimClassName -eq 'MSFT_TaskLogonTrigger' -and (!$_.UserId -or $_.UserId -in $users)
        })
        if (!$logons.Count) { continue }
        foreach ($action in $task.Actions) {
            if (!$action.Execute) { continue }
            $exe = [Environment]::ExpandEnvironmentVariables($action.Execute.Trim('"'))
            $arguments = [Environment]::ExpandEnvironmentVariables([string]$action.Arguments).Trim()
            $kind = if ($exe -eq $Target -and $arguments -match '^ui\s+--no-open$') {
                'direct'
            } elseif ($exe -eq $wscript -and $arguments -eq $expected -and (Split-Path -Leaf $Target) -eq 'warigari.exe') {
                Get-WarigariLauncherKind $launcher $Digest
            }
            if ($kind) {
                [pscustomobject]@{
                    Task = $task
                    Kind = $kind
                    Enabled = $task.Settings.Enabled -and $task.State -ne 'Disabled' -and
                        @($logons | Where-Object Enabled).Count -gt 0
                }
                break
            }
        }
    }
}
