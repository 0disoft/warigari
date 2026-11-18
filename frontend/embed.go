// Package frontend supplies the production UI bundled into the Go executable.
package frontend

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var assets embed.FS

func Assets() fs.FS {
	files, err := fs.Sub(assets, "dist")
	if err != nil {
		panic("embedded frontend root is unavailable")
	}
	return files
}
