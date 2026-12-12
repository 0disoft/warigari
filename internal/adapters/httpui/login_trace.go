package httpui

import (
	"bufio"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"warigari/internal/adapters/storage"
)

const (
	loginTraceLimit  = 128 * 1024
	loginLauncherLog = "login-launch.log"
	loginProcessLog  = "login-launch-process.log"
	loginUILog       = "login-launch-ui.log"
)

var (
	loginRunID       = regexp.MustCompile(`(?i)^rad[0-9a-f]{4,8}\.tmp$`)
	loginTraceCode   = regexp.MustCompile(`^[A-Z][A-Z_0-9]{0,79}$`)
	loginTraceCommit = regexp.MustCompile(`^(git:)?[0-9a-f]{40}([0-9a-f]{24})?$`)
)

type loginTimeline struct {
	TaskStartedAt *time.Time   `json:"taskStartedAt,omitempty"`
	RunID         string       `json:"runId,omitempty"`
	Stages        []loginStage `json:"stages,omitempty"`
}

type loginStage struct {
	Kind      string    `json:"kind"`
	At        time.Time `json:"at"`
	PID       int       `json:"pid,omitempty"`
	ExitCode  *int      `json:"exitCode,omitempty"`
	State     string    `json:"state,omitempty"`
	Commit    string    `json:"commit,omitempty"`
	ErrorCode string    `json:"errorCode,omitempty"`
}

type loginTrace struct {
	folder string
	id     string
	mu     sync.Mutex
}

func currentLoginTrace(noOpen bool) *loginTrace {
	if runtime.GOOS != "windows" || !noOpen {
		return nil
	}
	id := os.Getenv("WARIGARI_LOGIN_TRACE_ID")
	if !loginRunID.MatchString(id) {
		return nil
	}
	executable, err := os.Executable()
	if err != nil || !strings.EqualFold(filepath.Base(executable), "warigari.exe") {
		return nil
	}
	folder := filepath.Dir(executable)
	timeline := readLoginTimeline(folder, nil)
	if timeline == nil || timeline.RunID != id || !slices.ContainsFunc(timeline.Stages, func(stage loginStage) bool {
		return stage.Kind == "app-launch-request"
	}) {
		return nil
	}
	return &loginTrace{folder: folder, id: id}
}

func (trace *loginTrace) record(at time.Time, stage, details string) {
	if trace == nil {
		return
	}
	trace.mu.Lock()
	defer trace.mu.Unlock()
	root, err := os.OpenRoot(trace.folder)
	if err != nil {
		return
	}
	defer root.Close()
	info, err := root.Lstat(loginUILog)
	if err == nil {
		if !info.Mode().IsRegular() || info.Size() >= loginTraceLimit {
			return
		}
	} else if !os.IsNotExist(err) {
		return
	}
	file, err := root.OpenFile(loginUILog, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return
	}
	defer file.Close()
	_, _ = fmt.Fprintf(file, "%s [%s] %s%s\n", at.UTC().Format(time.RFC3339Nano), trace.id, stage, details)
}

func (trace *loginTrace) recordCatalog(check storage.CheckRecord) {
	if trace == nil {
		return
	}
	details := " state=" + check.State
	if loginTraceCommit.MatchString(check.Commit) {
		details += " commit=" + check.Commit
	}
	if loginTraceCode.MatchString(check.ErrorCode) {
		details += " error=" + check.ErrorCode
	}
	trace.record(check.FinishedAt, "catalog-"+check.Source+"-finished", details)
}

type loginTraceLine struct {
	id string
	loginStage
}

func readLoginTimeline(folder string, taskStartedAt *time.Time) *loginTimeline {
	timeline := &loginTimeline{TaskStartedAt: taskStartedAt}
	root, err := os.OpenRoot(folder)
	if err == nil {
		defer root.Close()
		launcher := readLoginTraceLines(root, loginLauncherLog)
		index := len(launcher) - 1
		for index >= 0 && launcher[index].Kind != "launcher-entered" {
			index--
		}
		if index >= 0 {
			first := launcher[index]
			// Script timestamps in the original launcher have one-second resolution.
			if taskStartedAt == nil || !taskStartedAt.After(first.At.Add(time.Second)) {
				timeline.RunID = first.id
				lines := append(launcher[index:], readLoginTraceLines(root, loginProcessLog)...)
				lines = append(lines, readLoginTraceLines(root, loginUILog)...)
				for _, line := range lines {
					if line.id == timeline.RunID && !line.At.Before(first.At) {
						timeline.Stages = append(timeline.Stages, line.loginStage)
					}
				}
				slices.SortStableFunc(timeline.Stages, func(a, b loginStage) int { return a.At.Compare(b.At) })
			}
		}
	}
	if timeline.TaskStartedAt == nil && timeline.RunID == "" {
		return nil
	}
	return timeline
}

func readLoginTraceLines(root *os.Root, name string) []loginTraceLine {
	var lines []loginTraceLine
	for _, path := range []string{name + ".previous", name} {
		info, err := root.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() > loginTraceLimit+4096 {
			continue
		}
		file, err := root.Open(path)
		if err != nil {
			continue
		}
		scanner := bufio.NewScanner(io.LimitReader(file, loginTraceLimit+4096))
		for scanner.Scan() {
			if line, ok := parseLoginTraceLine(scanner.Text()); ok {
				lines = append(lines, line)
			}
		}
		_ = file.Close()
	}
	return lines
}

func parseLoginTraceLine(raw string) (loginTraceLine, bool) {
	var line loginTraceLine
	if len(raw) > 512 {
		return line, false
	}
	fields := strings.Fields(raw)
	if len(fields) < 3 || !strings.HasPrefix(fields[1], "[") || !strings.HasSuffix(fields[1], "]") {
		return line, false
	}
	line.id = fields[1][1 : len(fields[1])-1]
	if !loginRunID.MatchString(line.id) {
		return line, false
	}
	line.At = parseLoginTraceTime(fields[0])
	line.Kind = fields[2]
	switch line.Kind {
	case "launcher-entered", "filesystem-ready", "shell-create-request", "shell-ready",
		"working-directory-set-request", "working-directory-ready", "observer-launch-request",
		"observer-launch-returned", "observer-entered", "observer-wmi-connect-request", "observer-wmi-ready",
		"observer-watching", "observer-parent-not-found", "observer-launcher-exited", "observer-timed-out",
		"app-launch-request", "app-process-observed", "app-exited", "app-launch-failed", "shell-create-failed",
		"working-directory-set-failed", "observer-launch-failed", "observer-wmi-connect-failed", "trace-context-failed",
		"ui-entered", "ui-ready", "ui-reused", "ui-startup-failed", "catalog-startup-started",
		"catalog-startup-finished", "catalog-interval-started", "catalog-interval-finished":
	default:
		return line, false
	}
	for _, field := range fields[3:] {
		key, value, _ := strings.Cut(field, "=")
		switch key {
		case "pid":
			line.PID, _ = strconv.Atoi(value)
		case "exit_code":
			if code, err := strconv.Atoi(value); err == nil {
				line.ExitCode = &code
			}
		case "created_local":
			if line.Kind == "app-process-observed" {
				line.At = parseLoginTraceTime(value)
			}
		case "state":
			switch value {
			case "unconfigured", "no-catalog", "current", "applied", "conflict", "failed", "waiting", "blocked":
				line.State = value
			}
		case "commit":
			if loginTraceCommit.MatchString(value) {
				line.Commit = value
			}
		case "error":
			if _, err := strconv.ParseInt(value, 10, 32); err == nil || loginTraceCode.MatchString(value) {
				line.ErrorCode = value
			}
		}
	}
	return line, !line.At.IsZero()
}

func parseLoginTraceTime(value string) time.Time {
	if at, err := time.Parse(time.RFC3339Nano, value); err == nil {
		return at.UTC()
	}
	at, _ := time.ParseInLocation("2006-01-02T15:04:05", value, time.Local)
	return at.UTC()
}
