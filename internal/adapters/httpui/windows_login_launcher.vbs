Option Explicit

Dim files, folder, exe, logPath, runId, entered, filesReady, shell, result, failure, environment
entered = Now
folder = Left(WScript.ScriptFullName, InStrRev(WScript.ScriptFullName, "\"))
exe = folder & "warigari.exe"
logPath = folder & "login-launch.log"
Set files = Nothing
On Error Resume Next
Set files = CreateObject("Scripting.FileSystemObject")
On Error GoTo 0
filesReady = Now

If WScript.Arguments.Count = 2 Then
    If WScript.Arguments(0) = "observe" Then
        runId = WScript.Arguments(1)
        logPath = folder & "login-launch-process.log"
        ObserveChild
    End If
    WScript.Quit 0
End If

runId = "no-id"
On Error Resume Next
If Not files Is Nothing Then runId = files.GetTempName()
On Error GoTo 0
RotateLog logPath
RotateLog folder & "login-launch-process.log"
RotateLog folder & "login-launch-ui.log"
LogAt entered, "launcher-entered", ""
LogAt filesReady, "filesystem-ready", ""
LogStage "shell-create-request", ""
On Error Resume Next
Set shell = CreateObject("WScript.Shell")
failure = Err.Number
On Error GoTo 0
If failure <> 0 Then
    LogStage "shell-create-failed", "error=" & failure
    WScript.Quit 1
End If
LogStage "shell-ready", ""

LogStage "working-directory-set-request", ""
On Error Resume Next
shell.CurrentDirectory = folder
failure = Err.Number
On Error GoTo 0
If failure <> 0 Then
    LogStage "working-directory-set-failed", "error=" & failure
    WScript.Quit 1
End If
LogStage "working-directory-ready", ""

If runId <> "no-id" Then
    LogStage "observer-launch-request", ""
    On Error Resume Next
    shell.Run Quote(WScript.FullName) & " //B //Nologo " & Quote(WScript.ScriptFullName) & " observe " & runId, 0, False
    failure = Err.Number
    On Error GoTo 0
    If failure <> 0 Then
        LogStage "observer-launch-failed", "error=" & failure
    Else
        LogStage "observer-launch-returned", ""
    End If
End If

On Error Resume Next
Set environment = shell.Environment("PROCESS")
environment("WARIGARI_LOGIN_TRACE_ID") = runId
failure = Err.Number
On Error GoTo 0
If failure <> 0 Then LogStage "trace-context-failed", "error=" & failure

LogStage "app-launch-request", ""
On Error Resume Next
result = shell.Run(Quote(exe) & " ui --no-open", 0, True)
failure = Err.Number
On Error GoTo 0
If failure <> 0 Then
    LogStage "app-launch-failed", "error=" & failure
    WScript.Quit 1
End If
LogStage "app-exited", "exit_code=" & result
WScript.Quit result

Sub ObserveChild
    Dim wmi, launcherPid, suffix, p, attempt, failureNumber, command, launcherAlive
    LogStage "observer-entered", ""
    LogStage "observer-wmi-connect-request", ""
    On Error Resume Next
    Set wmi = GetObject("winmgmts:\\.\root\cimv2")
    failureNumber = Err.Number
    On Error GoTo 0
    If failureNumber <> 0 Then
        LogStage "observer-wmi-connect-failed", "error=" & failureNumber
        Exit Sub
    End If
    LogStage "observer-wmi-ready", ""
    suffix = Quote(WScript.ScriptFullName) & " observe " & runId
    launcherPid = 0
    For Each p In wmi.ExecQuery("SELECT ParentProcessId, CommandLine FROM Win32_Process WHERE Name = 'wscript.exe'")
        If Not IsNull(p.CommandLine) Then
            command = Trim(p.CommandLine)
            If StrComp(Right(command, Len(suffix)), suffix, vbTextCompare) = 0 Then
                launcherPid = p.ParentProcessId
                Exit For
            End If
        End If
    Next
    If launcherPid = 0 Then
        LogStage "observer-parent-not-found", ""
        Exit Sub
    End If
    LogStage "observer-watching", "launcher_pid=" & launcherPid
    ' The child may already exist by the time the observer starts.
    For attempt = 1 To 600
        launcherAlive = False
        For Each p In wmi.ExecQuery("SELECT ProcessId, ExecutablePath, CreationDate FROM Win32_Process WHERE ProcessId = " & launcherPid & " OR (Name = 'warigari.exe' AND ParentProcessId = " & launcherPid & ")")
            If p.ProcessId = launcherPid Then
                launcherAlive = True
            ElseIf Not IsNull(p.ExecutablePath) Then
                If StrComp(p.ExecutablePath, exe, vbTextCompare) = 0 Then
                    LogStage "app-process-observed", "pid=" & p.ProcessId & " created_local=" & ProcessStamp(p.CreationDate)
                    Exit Sub
                End If
            End If
        Next
        If Not launcherAlive Then
            LogStage "observer-launcher-exited", ""
            Exit Sub
        End If
        WScript.Sleep 500
    Next
    LogStage "observer-timed-out", ""
End Sub

Function Quote(value)
    Quote = Chr(34) & value & Chr(34)
End Function

Function Two(value)
    Two = Right("0" & value, 2)
End Function

Function Stamp(value)
    Stamp = Year(value) & "-" & Two(Month(value)) & "-" & Two(Day(value)) & "T" & Two(Hour(value)) & ":" & Two(Minute(value)) & ":" & Two(Second(value))
End Function

Function ProcessStamp(value)
    Dim offset, zone
    offset = Mid(value, 23, 3)
    zone = ""
    If IsNumeric(offset) Then
        zone = Mid(value, 22, 1) & Two(CInt(offset) \ 60) & ":" & Two(CInt(offset) Mod 60)
    End If
    ProcessStamp = Left(value, 4) & "-" & Mid(value, 5, 2) & "-" & Mid(value, 7, 2) & "T" & Mid(value, 9, 2) & ":" & Mid(value, 11, 2) & ":" & Mid(value, 13, 9) & zone
End Function

Sub LogStage(stage, details)
    LogAt Now, stage, details
End Sub

Sub LogAt(value, stage, details)
    Dim output, suffix
    If files Is Nothing Then Exit Sub
    suffix = ""
    If Len(details) > 0 Then suffix = " " & details
    ' Diagnostic writes must never stop a scheduled launch.
    On Error Resume Next
    If files.FileExists(logPath) Then
        If files.GetFile(logPath).Size >= 131072 Then Exit Sub
    End If
    Set output = files.OpenTextFile(logPath, 8, True, 0)
    If Err.Number = 0 Then
        output.WriteLine Stamp(value) & " [" & runId & "] " & stage & suffix
        output.Close
    End If
    On Error GoTo 0
End Sub

Sub RotateLog(path)
    If files Is Nothing Then Exit Sub
    On Error Resume Next
    If files.FileExists(path) Then
        If files.GetFile(path).Size >= 131072 Then
            If files.FileExists(path & ".previous") Then files.DeleteFile path & ".previous"
            files.MoveFile path, path & ".previous"
        End If
    End If
    On Error GoTo 0
End Sub
