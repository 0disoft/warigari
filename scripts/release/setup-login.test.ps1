param([string]$Setup, [string]$Install)
$ErrorActionPreference = 'Stop'
Import-Module ScheduledTasks
$fixture = @{ Tasks = @(); Registrations = 0 }

function Get-ScheduledTask { $fixture.Tasks }
function Register-ScheduledTask {
    [CmdletBinding(SupportsShouldProcess)]
    param($TaskName, $TaskPath, $Action, $Trigger, $Principal, $Settings, $Description)
    if (!$PSCmdlet.ShouldProcess($TaskName)) { return }
    $fixture.Registrations++
    $fixture.Tasks += [pscustomobject]@{
        TaskName = $TaskName; TaskPath = $TaskPath; Actions = @($Action); Triggers = @($Trigger)
        Principal = $Principal; Settings = $Settings; State = 'Ready'
    }
}

# Use the expanded TEMP path for both the direct task and the windowless launcher.
$installedExe = Get-Item -LiteralPath (Join-Path $Install 'warigari.exe')
$exe = $installedExe.FullName
$launcher = Join-Path $installedExe.DirectoryName 'LaunchAtSignIn.vbs'
& $Setup -ExecutablePath $exe -WhatIf
if ($fixture.Registrations -or (Test-Path -LiteralPath $launcher)) { throw 'WhatIf mutated the installation.' }
& $Setup -ExecutablePath $exe
& $Setup -ExecutablePath $exe
$task = $fixture.Tasks[0]
if ($fixture.Registrations -ne 1) { throw 'Setup registered the task more than once.' }
if ($task.Actions[0].Arguments -cne ('//B //Nologo "' + $launcher + '"')) {
    throw "Unexpected launcher arguments for '$launcher': $($task.Actions[0].Arguments)"
}
# Compare the native CIM values, which can be numeric on Windows PowerShell.
$ignoreNew = (New-ScheduledTaskSettingsSet -MultipleInstances IgnoreNew).MultipleInstances
if ($task.Settings.MultipleInstances -ne $ignoreNew) {
    throw "Unexpected multiple instance policy: $($task.Settings.MultipleInstances)"
}
if ($task.Triggers[0].Delay -ne 'PT15S') {
    throw "Unexpected logon delay: $($task.Triggers[0].Delay)"
}
$legacy = @'
Option Explicit
Dim shell, files, exe, result
Set shell = CreateObject("WScript.Shell")
Set files = CreateObject("Scripting.FileSystemObject")
exe = files.BuildPath(files.GetParentFolderName(WScript.ScriptFullName), "warigari.exe")
shell.CurrentDirectory = files.GetParentFolderName(exe)
result = shell.Run("""" & exe & """ ui --no-open", 0, True)
WScript.Quit result
'@
Set-Content -LiteralPath $launcher -Value $legacy -Encoding ASCII
$fixture.Tasks[0].State = 'Disabled'
& $Setup -ExecutablePath $exe
$backups = @(Get-ChildItem -LiteralPath $Install -Filter 'LaunchAtSignIn.previous-*.vbs')
if ($fixture.Registrations -ne 1 -or $fixture.Tasks[0].State -ne 'Disabled' -or $backups.Count -ne 1 -or
    (Get-Content -Raw -LiteralPath $backups[0].FullName).Trim() -cne $legacy.Trim()) {
    throw 'The legacy launcher or task settings were not preserved as expected.'
}
Set-Content -LiteralPath $launcher -Value 'unrecognized contents' -Encoding ASCII
$refused = $false
try { & $Setup -ExecutablePath $exe } catch { $refused = $_.Exception.Message -like '*unknown contents*' }
if (!$refused -or (Get-Content -LiteralPath $launcher) -cne 'unrecognized contents') {
    throw 'Setup failed to preserve an unknown launcher.'
}
$fixture.Tasks[0].Actions[0].Execute = $exe
$fixture.Tasks[0].Actions[0].Arguments = 'ui --no-open'
& $Setup -ExecutablePath $exe
if ($fixture.Registrations -ne 1 -or (Get-Content -LiteralPath $launcher) -cne 'unrecognized contents') {
    throw 'A direct launch task was not reused.'
}
