package storage

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"warigari/internal/adapters/discovery"
	"warigari/internal/domain"
)

func VerifyRoot(value, dataDirectory string, others []string) (string, string, error) {
	if !filepath.IsAbs(value) {
		return "", "", domain.Fail("PATH_INVALID", "Choose an existing absolute directory.")
	}
	canonical, err := filepath.EvalSymlinks(filepath.Clean(value))
	if err != nil {
		return "", "", domain.Fail("PATH_INVALID", "The selected root does not exist or cannot be resolved.")
	}
	if filepath.Dir(canonical) == canonical {
		return "", "", domain.Fail("PATH_INVALID", "A filesystem root cannot be a workspace root.")
	}
	file, err := os.Open(canonical)
	if err != nil {
		return "", "", domain.Fail("PATH_INVALID", "The selected directory is not readable.")
	}
	info, err := file.Stat()
	_ = file.Close()
	if err != nil || !info.IsDir() {
		return "", "", domain.Fail("PATH_INVALID", "The selected root must be an existing directory.")
	}
	resolvedData, err := resolveFuturePath(dataDirectory)
	if err != nil {
		return "", "", domain.Fail("PATH_INVALID", "The application storage path cannot be resolved.")
	}
	if overlaps(canonical, resolvedData) {
		return "", "", domain.Fail("PATH_CONFLICT", "Workspace and private application storage must be separate.")
	}
	for _, other := range others {
		if overlaps(canonical, other) {
			return "", "", domain.Fail("PATH_CONFLICT", "Workspace roots cannot overlap.")
		}
		otherInfo, err := os.Stat(other)
		if err == nil {
			if sameAncestor(canonical, otherInfo) || sameAncestor(other, info) {
				return "", "", domain.Fail("PATH_CONFLICT", "These paths refer to overlapping physical directories.")
			}
		}
	}
	evidence, err := discovery.Identity(canonical)
	if err != nil {
		return "", "", domain.Fail("IO_FAILED", "The selected root identity cannot be inspected.")
	}
	return canonical, domain.Digest([]byte(evidence)), nil
}
func overlaps(a, b string) bool {
	a = filepath.Clean(a)
	b = filepath.Clean(b)
	if runtime.GOOS == "windows" || runtime.GOOS == "darwin" {
		a = domain.Fold(a)
		b = domain.Fold(b)
	}
	return a == b || strings.HasPrefix(a, b+string(filepath.Separator)) || strings.HasPrefix(b, a+string(filepath.Separator))
}
func sameAncestor(value string, other os.FileInfo) bool {
	for {
		if info, err := os.Stat(value); err == nil && os.SameFile(info, other) {
			return true
		}
		parent := filepath.Dir(value)
		if parent == value {
			return false
		}
		value = parent
	}
}

// Resolve existing ancestors before appending absent path components.
func resolveFuturePath(value string) (string, error) {
	suffix := []string{}
	for {
		canonical, err := filepath.EvalSymlinks(value)
		if err == nil {
			for i := len(suffix) - 1; i >= 0; i-- {
				canonical = filepath.Join(canonical, suffix[i])
			}
			return canonical, nil
		}
		if !os.IsNotExist(err) {
			return "", err
		}
		parent := filepath.Dir(value)
		if parent == value {
			return "", err
		}
		suffix = append(suffix, filepath.Base(value))
		value = parent
	}
}
