package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"
	"warigari/internal/adapters/cli"
	"warigari/internal/application"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	code := cli.Execute(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr, application.New())
	stop()
	os.Exit(code)
}
