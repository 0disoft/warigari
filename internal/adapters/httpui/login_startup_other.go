//go:build !windows

package httpui

import "context"

func readLoginStartup(context.Context) loginStartupStatus {
	return loginStartupStatus{State: "unavailable"}
}
