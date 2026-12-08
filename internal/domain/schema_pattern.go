package domain

import (
	"regexp"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"
)

const (
	relativePathPattern = `^(?!/)(?![A-Za-z]:)(?!.*//)(?!.*(?:^|/)\.\.?(?:/|$))[^\\\u0000-\u001f\u007f]+$`
	// These are the whitespace matches accepted by the previous schema engine.
	schemaSpace = `\x{0009}-\x{000d}\x{0020}\x{00a0}\x{1680}\x{2000}-\x{200a}\x{2028}\x{2029}\x{202f}\x{205f}\x{3000}\x{feff}`
)

var schemaUnicodeEscape = regexp.MustCompile(`\\u[0-9A-Fa-f]{4}|\\\\`)

type schemaPattern struct {
	source string
	match  func(string) bool
}

func (p schemaPattern) String() string            { return p.source }
func (p schemaPattern) MatchString(s string) bool { return p.match(s) }

func compileSchemaPattern(source string) (jsonschema.Regexp, error) {
	// Match the embedded contracts in linear time without a wall-clock deadline.
	// Keep the old engine's character classes and end-of-input behavior for
	// documents already on disk.
	pattern := source
	switch source {
	case `\S`:
		pattern = "[^" + schemaSpace + "]"
	case `^\S(?:.*\S)?$`:
		nonSpace := "[^" + schemaSpace + "]"
		pattern = "^" + nonSpace + `(?:[^\r\n]*` + nonSpace + ")?$"
	case `^https?://[^\s]+$`:
		pattern = "^https?://[^" + schemaSpace + "]+$"
	case `^refs/heads/.+`:
		pattern = `^refs/heads/[^\r\n]+`
	case relativePathPattern:
		pattern = `^[^\\\u0000-\u001f\u007f]+$`
	}
	pattern = schemaUnicodeEscape.ReplaceAllStringFunc(pattern, func(escape string) string {
		if len(escape) == 6 {
			return `\x{` + escape[2:] + "}"
		}
		return escape
	})
	re, err := regexp.Compile(pattern)
	if err != nil {
		return nil, err
	}
	match := re.MatchString
	if source == relativePathPattern {
		match = func(value string) bool {
			return re.MatchString(value) && relativePathSegments(value)
		}
	}
	return schemaPattern{source: source, match: match}, nil
}

func relativePathSegments(value string) bool {
	if strings.HasPrefix(value, "/") || strings.Contains(value, "//") {
		return false
	}
	if len(value) >= 2 && value[1] == ':' {
		first := value[0]
		if first >= 'A' && first <= 'Z' || first >= 'a' && first <= 'z' {
			return false
		}
	}
	for segment := range strings.SplitSeq(value, "/") {
		if segment == "." || segment == ".." {
			return false
		}
	}
	return true
}
