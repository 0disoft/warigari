package httpui

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"time"
	"warigari/frontend"
	"warigari/internal/application"
)

type Ready struct {
	URL        string `json:"url"`
	LaunchFile string `json:"launchFile"`
	Version    string `json:"version"`
}

func Run(ctx context.Context, app *application.Service, port int, useRememberedPort, noOpen, autoUpdate bool, ready func(Ready), diagnostics io.Writer) error {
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
	listener, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		if useRememberedPort && port != 0 {
			return fmt.Errorf("could not reuse the local UI port %d; stop the process using it or choose a port with --port", port)
		}
		return fmt.Errorf("could not listen on the selected loopback port")
	}
	defer listener.Close()
	origin := "http://" + listener.Addr().String()
	handler, err := New(origin, frontend.Assets(), app)
	if err != nil {
		return err
	}
	handler.sessionCache = cache
	handler.archiveAutoUpdate = autoUpdate
	handler.pruneSessions()
	if useRememberedPort && port == 0 {
		if err := createSessionFile(cache, "port", []byte(strconv.Itoa(listener.Addr().(*net.TCPAddr).Port))); err != nil {
			return fmt.Errorf("could not remember the local UI port: %w", err)
		}
	}
	directory, err := os.MkdirTemp("", "warigari-ui-")
	if err != nil {
		return fmt.Errorf("could not create a private launch directory")
	}
	defer os.RemoveAll(directory)
	launchURL := handler.LaunchURL()
	encoded, _ := json.Marshal(launchURL)
	launchFile := filepath.Join(directory, "open.html")
	page := "<!doctype html><meta charset=\"utf-8\"><title>Open Warigari</title><p>Connecting to your local Warigari session…</p><script>location.replace(" + string(encoded) + ")</script>"
	if err := os.WriteFile(launchFile, []byte(page), 0600); err != nil {
		return fmt.Errorf("could not write the private launch file")
	}
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: time.Minute, MaxHeaderBytes: 16 << 10, ErrorLog: log.New(io.Discard, "", 0)}
	finished := make(chan error, 1)
	go func() { finished <- server.Serve(listener) }()
	if app.AutoSyncEnabled {
		syncCtx, cancelSync := context.WithCancel(ctx)
		syncDone := make(chan struct{})
		go func() {
			defer close(syncDone)
			handler.runAutoSync(syncCtx, autoSyncInterval)
		}()
		defer func() {
			cancelSync()
			select {
			case <-syncDone:
			case <-time.After(6 * time.Second):
			}
		}()
	}
	ready(Ready{origin, launchFile, app.Version()["version"].(string)})
	if !noOpen {
		launchCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		if err := openBrowser(launchCtx, launchURL); err != nil {
			_, _ = fmt.Fprintln(diagnostics, "The browser could not be opened. Open the private launch file shown above.")
		}
		cancel()
	}
	if autoUpdate && app.SupportsArchiveUpdates() {
		updateCtx, cancel := context.WithCancel(ctx)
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
	case <-ctx.Done():
		stop, cancel := context.WithTimeout(context.Background(), 3*time.Second)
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

func openBrowser(ctx context.Context, target string) error {
	var command *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		command = exec.CommandContext(ctx, "rundll32.exe", "url.dll,FileProtocolHandler", target)
	case "darwin":
		command = exec.CommandContext(ctx, "open", target)
	default:
		command = exec.CommandContext(ctx, "xdg-open", target)
	}
	command.Stdout, command.Stderr = io.Discard, io.Discard
	return command.Run()
}
