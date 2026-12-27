//go:build !linux && !darwin

package storage

import "os"

// Without reliable per-file change evidence, always inspect the original journals.
func updateProof(*os.Root) string { return "" }
