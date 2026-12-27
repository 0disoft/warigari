package discovery

import (
	"path"
	"regexp"
	"strings"
)

type rule struct {
	include, anchored bool
	parts             []*regexp.Regexp
	globstar          []bool
}

// Patterns use slash separators and identical escaping on all native platforms.
// Parent traversal is decided by the scanner before child patterns can match.
func compileRules(policy Policy) []rule {
	result := []rule{}
	for _, patterns := range [][]string{policy.Patterns, policy.Exclude} {
		for _, line := range patterns {
			for strings.HasSuffix(line, " ") {
				slashes := 0
				for i := len(line) - 2; i >= 0 && line[i] == '\\'; i-- {
					slashes++
				}
				if slashes%2 == 1 {
					break
				}
				line = strings.TrimSuffix(line, " ")
			}
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			r := rule{}
			if strings.HasPrefix(line, "!") {
				r.include = true
				line = line[1:]
			}
			line = strings.TrimSuffix(line, "/")
			r.anchored = strings.Contains(line, "/")
			line = strings.TrimPrefix(line, "/")
			if line == "" {
				continue
			}
			valid := true
			for _, segment := range strings.Split(line, "/") {
				r.globstar = append(r.globstar, segment == "**")
				expression, err := regexp.Compile("^" + segmentExpression(segment) + "$")
				if err != nil {
					valid = false
					break
				}
				r.parts = append(r.parts, expression)
			}
			if valid {
				result = append(result, r)
			}
		}
	}
	return result
}
func segmentExpression(segment string) string {
	var out strings.Builder
	for i := 0; i < len(segment); i++ {
		switch segment[i] {
		case '\\':
			if i+1 < len(segment) {
				i++
				out.WriteString(regexp.QuoteMeta(segment[i : i+1]))
			} else {
				out.WriteString(`\\`)
			}
		case '*':
			out.WriteString(".*")
		case '?':
			out.WriteString(".")
		case '[':
			end := i + 1
			if end < len(segment) && (segment[end] == '!' || segment[end] == '^') {
				end++
			}
			if end < len(segment) && segment[end] == ']' {
				end++
			}
			// POSIX classes remain inside their enclosing bracket expression.
			for end < len(segment) {
				// Escaped brackets are members, not class delimiters.
				if segment[end] == '\\' && end+1 < len(segment) {
					end += 2
					continue
				}
				if segment[end] == '[' && end+1 < len(segment) && segment[end+1] == ':' {
					if close := strings.Index(segment[end+2:], ":]"); close >= 0 {
						end += close + 4
						continue
					}
				}
				if segment[end] == ']' {
					break
				}
				end++
			}
			if end == len(segment) {
				out.WriteString(`\[`)
				continue
			}
			class := segment[i : end+1]
			if strings.HasPrefix(class, "[!") {
				class = "[^" + class[2:]
			}
			// Git quotes the next character literally, whereas Go treats
			// escapes such as \d as regex operators and rejects others.
			for j := 0; j < len(class); j++ {
				if class[j] == '\\' && j+1 < len(class) {
					j++
					if strings.ContainsRune(`\[]^-`, rune(class[j])) {
						out.WriteByte('\\')
					}
				}
				out.WriteByte(class[j])
			}
			i = end
		default:
			out.WriteString(regexp.QuoteMeta(segment[i : i+1]))
		}
	}
	return out.String()
}
func (r rule) matches(parts []string) bool {
	if !r.anchored {
		// Callers have already checked each ancestor before descending.
		// A parent exception must not reopen an excluded child.
		return r.parts[0].MatchString(parts[len(parts)-1])
	}
	// In **/name the leading globstar can consume every ancestor.
	// Only the last component can satisfy the final pattern.
	if len(r.parts) == 2 && r.globstar[0] && !r.globstar[1] {
		return r.parts[1].MatchString(parts[len(parts)-1])
	}
	seen := map[[2]int]bool{}
	var visit func(int, int) bool
	visit = func(pattern, position int) bool {
		key := [2]int{pattern, position}
		if seen[key] {
			return false
		}
		seen[key] = true
		if pattern == len(r.parts) {
			return position == len(parts)
		}
		if r.globstar[pattern] {
			if pattern == len(r.parts)-1 {
				return position < len(parts)
			}
			for next := position; next <= len(parts); next++ {
				if visit(pattern+1, next) {
					return true
				}
			}
			return false
		}
		return position < len(parts) && r.parts[pattern].MatchString(parts[position]) && visit(pattern+1, position+1)
	}
	return visit(0, 0)
}
func excluded(policy Policy, rules []rule, relative string) bool {
	base := strings.ToLower(path.Base(relative))
	if base == ".git" || base == ".warigari" {
		return true
	}
	excluded := false
	for _, name := range DefaultExclusions {
		if base == name {
			excluded = true
			for _, off := range policy.Disabled {
				if off == name {
					excluded = false
				}
			}
		}
	}
	parts := strings.Split(relative, "/")
	for _, r := range rules {
		if r.matches(parts) {
			excluded = !r.include
		}
	}
	return excluded
}
