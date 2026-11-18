//go:build !windows

package storage

import "os"

func replace(root *os.Root, from, to string) error { return root.Rename(from, to) }
func syncDirectory(root *os.Root, name string) error {
	file, err := root.Open(name)
	if err != nil {
		return err
	}
	defer file.Close()
	return file.Sync()
}
