[CmdletBinding(SupportsShouldProcess)]
param([string]$ExecutablePath = (Join-Path $PSScriptRoot 'warigari.exe'))

$ErrorActionPreference = 'Stop'

# BEGIN WARIGARI TASK MATCHER

$executable = Get-Item -LiteralPath $ExecutablePath -Force
if ($executable.Name -ine 'warigari.exe' -or !$executable.Exists -or $executable.PSIsContainer -or
    ($executable.Attributes -band [IO.FileAttributes]::ReparsePoint)) {
    throw 'Select an installed warigari.exe at its permanent location.'
}
$source = Join-Path $PSScriptRoot 'LaunchAtSignIn.vbs'
$packaged = Get-Item -LiteralPath $source -Force
if ($packaged.PSIsContainer -or ($packaged.Attributes -band [IO.FileAttributes]::ReparsePoint) -or
    !$packaged.Length -or $packaged.Length -gt 8192) {
    throw 'Use Setup-Login.ps1 and LaunchAtSignIn.vbs from the same verified Warigari ZIP.'
}
$digest = Get-WarigariLauncherDigest $source
$folder = $executable.DirectoryName
$destination = Join-Path $folder 'LaunchAtSignIn.vbs'
$identity = [Security.Principal.WindowsIdentity]::GetCurrent()
$existing = $null
$matchingTasks = @(Find-WarigariLogonTasks $executable.FullName $digest $identity)
if ($matchingTasks.Count -gt 1) { throw 'Several logon tasks match this installation. Review them in Task Scheduler first.' }
if ($matchingTasks.Count -eq 1) {
    $existing = $matchingTasks[0]
    if ($existing.Kind -eq 'unrecognized') { throw 'The launcher used by the existing task is missing or has unknown contents.' }
    if ($existing.Kind -eq 'direct' -or $existing.Kind -eq 'current') {
        Write-Output ('Reusing logon task {0}{1} (enabled: {2}, launcher: {3}).' -f
            $existing.Task.TaskPath, $existing.Task.TaskName, $existing.Enabled, $existing.Kind)
        return
    }
} elseif (Get-ScheduledTask | Where-Object { $_.TaskName -eq 'Warigari' -and $_.TaskPath -eq '\' }) {
    throw 'The task \Warigari is already in use. Review it in Task Scheduler first.'
}

$kind = Get-WarigariLauncherKind $destination $digest
$destinationExists = Test-Path -LiteralPath $destination
if ($destinationExists -and $kind -eq 'unrecognized') {
    throw 'The existing LaunchAtSignIn.vbs has unknown contents. It was preserved.'
}
if (!$PSCmdlet.ShouldProcess($executable.FullName, 'Set up the Warigari logon launcher for the current user')) {
    return
}
if ($kind -ne 'current') {
    $token = [guid]::NewGuid().ToString('N')
    $pending = Join-Path $folder ('.warigari-login-' + $token + '.vbs')
    try {
        [IO.File]::Copy($source, $pending)
        if ((Get-WarigariLauncherDigest $pending) -cne $digest) { throw 'The copied launcher failed verification.' }
        if ($destinationExists) {
            $backup = Join-Path $folder ('LaunchAtSignIn.previous-' + $token + '.vbs')
            if ((Get-WarigariLauncherKind $destination $digest) -ne $kind) { throw 'The existing launcher changed during setup.' }
            [IO.File]::Replace($pending, $destination, $backup)
            Write-Output ('Previous launcher saved to ' + $backup)
        } else {
            [IO.File]::Move($pending, $destination)
        }
    } finally {
        if (Test-Path -LiteralPath $pending -PathType Leaf) { Remove-Item -LiteralPath $pending }
    }
}
if ($existing) {
    Write-Output ('Updated the launcher for {0}{1} (enabled: {2}).' -f
        $existing.Task.TaskPath, $existing.Task.TaskName, $existing.Enabled)
    return
}

$wscript = Join-Path $env:SystemRoot 'System32\wscript.exe'
$action = New-ScheduledTaskAction -Execute $wscript -Argument ('//B //Nologo "' + $destination + '"') -WorkingDirectory $folder
$trigger = New-ScheduledTaskTrigger -AtLogOn -User $identity.Name
$trigger.Delay = 'PT15S'
$principal = New-ScheduledTaskPrincipal -UserId $identity.Name -LogonType Interactive -RunLevel Limited
$settings = New-ScheduledTaskSettingsSet -MultipleInstances IgnoreNew -StartWhenAvailable -AllowStartIfOnBatteries -DontStopIfGoingOnBatteries -ExecutionTimeLimit ([TimeSpan]::Zero)
Register-ScheduledTask -TaskName 'Warigari' -TaskPath '\' -Action $action -Trigger $trigger -Principal $principal -Settings $settings -Description 'Start the Warigari local service at logon.' | Out-Null
Write-Output 'Registered \Warigari for the current user. It will start at the next sign-in.'
