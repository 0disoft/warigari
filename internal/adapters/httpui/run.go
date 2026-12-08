package httpui

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
	"warigari/frontend"
	"warigari/internal/adapters/updates"
	"warigari/internal/application"
)

type Ready struct {
	URL        string `json:"url"`
	LaunchFile string `json:"launchFile"`
	Version    string `json:"version"`
}

func writeLaunchFile(directory *os.Root, launchURL string) (string, error) {
	encoded, _ := json.Marshal(launchURL)
	const launchFile = "open.html"
	page := "<!doctype html><meta charset=\"utf-8\"><title>Open Warigari</title><p>Connecting to your local Warigari session…</p><script>location.replace(" + string(encoded) + ")</script>"
	temporary := ".launch-" + secret()
	if err := createSessionFile(directory, temporary, []byte(page)); err != nil {
		return "", fmt.Errorf("could not write the private launch file")
	}
	defer directory.Remove(temporary)
	if err := directory.Rename(temporary, launchFile); err != nil {
		return "", fmt.Errorf("could not publish the private launch file")
	}
	return filepath.Join(directory.Name(), launchFile), nil
}

func savePreferredPort(cache *os.Root, port int) error {
	temporary := ".port-" + secret()
	if err := createSessionFile(cache, temporary, []byte(strconv.Itoa(port))); err != nil {
		return err
	}
	defer cache.Remove(temporary)
	return cache.Rename(temporary, "port")
}

func Run(ctx context.Context, app *application.Service, port int, useRememberedPort, noOpen, autoUpdate bool, ready func(Ready), diagnostics io.Writer) (runErr error) {
	entered := time.Now()
	trace := currentLoginTrace(noOpen)
	trace.record(entered, "ui-entered", " pid="+strconv.Itoa(os.Getpid()))
	startupComplete := false
	defer func() {
		if !startupComplete && runErr != nil {
			trace.record(time.Now(), "ui-startup-failed", "")
		}
	}()
	updates.CleanupPreviousExecutables()
	cacheDirectory, err := app.UISessionCache()
	if err != nil {
		return err
	}
	cache, err := openSessionCache(cacheDirectory)
	if err != nil {
		return fmt.Errorf("could not open the private UI session cache: %w", err)
	}
	defer cache.Close()
	if useRememberedPort {
		port, err = preferredPort(cache)
		if err != nil {
			return fmt.Errorf("could not read the remembered UI port: %w", err)
		}
	}
	portChanged := false
	listener, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		if useRememberedPort && port != 0 {
			// If another Warigari UI instance for this profile is already running, hand off cleanly.
			handoff, running, handoffErr := RequestLaunch(ctx, app)
			if handoffErr != nil {
				return fmt.Errorf("could not confirm existing UI instance: %w", handoffErr)
			}
			if running {
				// A browser may open the handoff file after this process exits.
				// The private profile cache retains one file for the current handoff.
				launchFile, writeErr := writeLaunchFile(cache, handoff.LaunchURL)
				if writeErr != nil {
					return writeErr
				}
				ready(Ready{URL: handoff.URL, LaunchFile: launchFile, Version: handoff.Version})
				if !noOpen {
					launchCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
					openErr := openBrowser(launchCtx, launchFile)
					cancel()
					if openErr != nil {
						_, _ = fmt.Fprintln(diagnostics, "The browser could not be opened. Open the private launch file shown above.")
					}
				}
				trace.record(time.Now(), "ui-reused", "")
				return nil
			}
			// Unrelated process holds the remembered port: fall back to a free loopback port.
			listener, err = net.Listen("tcp4", "127.0.0.1:0")
			if err != nil {
				return fmt.Errorf("could not listen on the selected loopback port")
			}
			portChanged = true
		} else {
			return fmt.Errorf("could not listen on the selected loopback port")
		}
	}
	defer listener.Close()
	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()
	origin := "http://" + listener.Addr().String()
	handler, err := New(origin, frontend.Assets(), app)
	if err != nil {
		return err
	}
	controlToken := secret()
	handler.sessionCache = cache
	handler.archiveAutoUpdate = autoUpdate
	handler.loginTrace = trace
	handler.controlToken = controlToken
	handler.stopFunc = cancelRun
	handler.pruneSessions()
	if useRememberedPort && (port == 0 || portChanged) {
		if err := savePreferredPort(cache, listener.Addr().(*net.TCPAddr).Port); err != nil {
			return fmt.Errorf("could not remember the local UI port: %w", err)
		}
	}
	version := app.Version()["version"].(string)
	if err := saveInstance(cache, UIInstance{Origin: origin, ControlToken: controlToken, PID: os.Getpid(), Version: version}); err != nil {
		return fmt.Errorf("could not register the local UI instance: %w", err)
	}
	defer clearInstance(cache, controlToken)
	directory, err := os.MkdirTemp("", "warigari-ui-")
	if err != nil {
		return fmt.Errorf("could not create a private launch directory")
	}
	defer os.RemoveAll(directory)
	launchDirectory, err := os.OpenRoot(directory)
	if err != nil {
		return fmt.Errorf("could not open the private launch directory")
	}
	launchFile, err := writeLaunchFile(launchDirectory, handler.LaunchURL())
	_ = launchDirectory.Close()
	if err != nil {
		return err
	}
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: time.Minute, MaxHeaderBytes: 16 << 10, ErrorLog: log.New(io.Discard, "", 0)}
	finished := make(chan error, 1)
	go func() { finished <- server.Serve(listener) }()
	trace.record(time.Now(), "ui-ready", "")
	startupComplete = true
	jobsCtx, stopJobs := context.WithCancel(runCtx)
	jobsDone := make(chan struct{})
	go func() {
		defer close(jobsDone)
		handler.runApprovedJobs(jobsCtx)
	}()
	defer func() {
		stopJobs()
		select {
		case <-jobsDone:
		case <-time.After(6 * time.Second):
		}
	}()
	if app.AutoSyncEnabled {
		syncCtx, cancelSync := context.WithCancel(runCtx)
		syncDone := make(chan struct{})
		go func() {
			defer close(syncDone)
			handler.runAutoSync(syncCtx, autoSyncInterval, diagnostics)
		}()
		defer func() {
			cancelSync()
			select {
			case <-syncDone:
			case <-time.After(6 * time.Second):
			}
		}()
	}
	uploadDone := make(chan struct{})
	go func() {
		defer close(uploadDone)
		handler.runCatalogUploads(runCtx)
	}()
	defer func() {
		cancelRun()
		select {
		case <-uploadDone:
		case <-time.After(6 * time.Second):
		}
	}()
	ready(Ready{origin, launchFile, version})
	if !noOpen {
		launchCtx, cancel := context.WithTimeout(runCtx, 5*time.Second)
		if err := openBrowser(launchCtx, launchFile); err != nil {
			_, _ = fmt.Fprintln(diagnostics, "The browser could not be opened. Open the private launch file shown above.")
		}
		cancel()
	}
	if autoUpdate && app.SupportsArchiveUpdates() {
		updateCtx, cancel := context.WithCancel(runCtx)
		done := make(chan struct{})
		go func() {
			defer close(done)
			handler.runArchiveUpdates(updateCtx, diagnostics)
		}()
		defer func() {
			cancel()
			<-done
		}()
	}
	select {
	case <-runCtx.Done():
		stop, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := server.Shutdown(stop); err != nil {
			_ = server.Close()
		}
		return nil
	case err := <-finished:
		if err == http.ErrServerClosed {
			return nil
		}
		return fmt.Errorf("the local UI server stopped unexpectedly")
	}
}

func openBrowser(ctx context.Context, launchFile string) error {
	command, err := launchBrowserCommand(ctx, launchFile)
	if err != nil {
		return err
	}
	command.Stdout, command.Stderr = io.Discard, io.Discard
	return command.Run()
}

func launchBrowserCommand(ctx context.Context, launchFile string) (*exec.Cmd, error) {
	if !filepath.IsAbs(launchFile) {
		return nil, fmt.Errorf("the private launch file must have an absolute path")
	}
	fileURL := url.URL{Scheme: "file", Path: filepath.ToSlash(launchFile)}
	if runtime.GOOS == "windows" {
		if unc, ok := strings.CutPrefix(fileURL.Path, "//"); ok {
			host, path, ok := strings.Cut(unc, "/")
			if !ok || host == "" {
				return nil, fmt.Errorf("invalid private launch file path")
			}
			fileURL.Host, fileURL.Path = host, "/"+path
		} else {
			fileURL.Path = "/" + fileURL.Path
		}
	}
	target := fileURL.String()
	switch runtime.GOOS {
	case "windows":
		return exec.CommandContext(ctx, "rundll32.exe", "url.dll,FileProtocolHandler", target), nil
	case "darwin":
		return exec.CommandContext(ctx, "open", target), nil
	default:
		return exec.CommandContext(ctx, "xdg-open", target), nil
	}
}
