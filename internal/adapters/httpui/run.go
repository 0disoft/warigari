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
	"time"
	"warigari/frontend"
	"warigari/internal/application"
)

type Ready struct {
	URL        string `json:"url"`
	LaunchFile string `json:"launchFile"`
	Version    string `json:"version"`
}

func Run(ctx context.Context, app *application.Service, port int, noOpen bool, ready func(Ready), diagnostics io.Writer) error {
	listener, err := net.Listen("tcp4", fmt.Sprintf("127.0.0.1:%d", port))
	if err != nil {
		return fmt.Errorf("could not listen on the selected loopback port")
	}
	defer listener.Close()
	origin := "http://" + listener.Addr().String()
	handler, err := New(origin, frontend.Assets(), app)
	if err != nil {
		return err
	}
	directory, err := os.MkdirTemp("", "warigari-ui-")
	if err != nil {
		return fmt.Errorf("could not create a private launch directory")
	}
	defer os.RemoveAll(directory)
	encoded, _ := json.Marshal(handler.LaunchURL())
	launchFile := filepath.Join(directory, "open.html")
	page := "<!doctype html><meta charset=\"utf-8\"><title>Open Warigari</title><p>Connecting to your local Warigari session…</p><script>location.replace(" + string(encoded) + ")</script>"
	if err := os.WriteFile(launchFile, []byte(page), 0600); err != nil {
		return fmt.Errorf("could not write the private launch file")
	}
	server := &http.Server{Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 15 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: time.Minute, MaxHeaderBytes: 16 << 10, ErrorLog: log.New(io.Discard, "", 0)}
	finished := make(chan error, 1)
	go func() { finished <- server.Serve(listener) }()
	ready(Ready{origin, launchFile, app.Version()["version"].(string)})
	if !noOpen {
		launchCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		if err := openBrowser(launchCtx, handler.LaunchURL()); err != nil {
			_, _ = fmt.Fprintln(diagnostics, "The browser could not be opened. Open the private launch file shown above.")
		}
		cancel()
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
