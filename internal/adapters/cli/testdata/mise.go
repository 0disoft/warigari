// This test executable stands in for both mise and its installed Node binary.
package main

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
)

func main() {
	if len(os.Args) == 2 && os.Args[1] == "--version" {
		fmt.Println("v22.14.0")
		return
	}
	dir := os.Getenv("MISE_DATA_DIR")
	cwd, err := os.Getwd()
	if err != nil || cwd != dir || os.Getenv("HOME") != dir ||
		len(os.Args) != 3 || os.Args[1] != "install" || os.Args[2] != "node@22.14.0" {
		os.Exit(21)
	}
	self, err := os.Executable()
	if err != nil {
		panic(err)
	}
	raw, err := os.ReadFile(self)
	if err != nil {
		panic(err)
	}
	bin := filepath.Join(dir, "installs", "node", "22.14.0", "bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		panic(err)
	}
	name := "node"
	if runtime.GOOS == "windows" {
		name += ".exe"
	}
	file, err := os.OpenFile(filepath.Join(bin, name), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0700)
	if err != nil {
		panic(err)
	}
	if _, err := file.Write(raw); err != nil {
		panic(err)
	}
	if err := file.Close(); err != nil {
		panic(err)
	}
}
