package gitclient

import "strings"

// ValidBranchName accepts a literal branch name, including Unicode names. It
// excludes revision expressions and option-like values.
func ValidBranchName(name string) bool {
	if name == "" || len(name) > 255 || name == "HEAD" || name == "@" ||
		strings.HasPrefix(name, "-") || strings.HasSuffix(name, ".") ||
		strings.Contains(name, "..") || strings.Contains(name, "@{") ||
		strings.ContainsAny(name, " ~^:?*[\\") {
		return false
	}
	for _, part := range strings.Split(name, "/") {
		if part == "" || strings.HasPrefix(part, ".") || strings.HasSuffix(part, ".lock") {
			return false
		}
	}
	for _, char := range name {
		if char < 32 || char == 127 {
			return false
		}
	}
	return true
}
