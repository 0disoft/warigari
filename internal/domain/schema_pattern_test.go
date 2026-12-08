package domain

import (
	"strings"
	"testing"
	"warigari"

	"github.com/dlclark/regexp2"
)

func TestSchemaPatternsPreserveLegacyMatches(t *testing.T) {
	patterns := map[string]bool{}
	var collect func(any)
	collect = func(schema any) {
		switch node := schema.(type) {
		case map[string]any:
			if pattern, ok := node["pattern"].(string); ok {
				patterns[pattern] = true
			}
			for pattern := range object(node["patternProperties"]) {
				patterns[pattern] = true
			}
			for _, child := range node {
				collect(child)
			}
		case []any:
			for _, child := range node {
				collect(child)
			}
		}
	}
	collect(warigari.Contracts()["schemas"])
	inputs := []string{
		"", "a", "some text", "a\nb", "a\rb", "a\u2028b", "a😀b",
		"refs/heads/main", "refs/heads/\r", "refs/heads/\u2028", "https://example.com",
		"https://example.com/\u00a0", "https://example.com/\ufeff", "https://example.com/한글",
		"/var/www", "D:/dev", "D:relative", "a:/absolute", "1:/relative", "C:\\dev", "\\\\server\\share",
		".", "./a", "..", "a/.", "a/..", "a/../b", "a/./b", "a/.../b", "a/b/", "a//b", "/a/b",
		"a\\b", "projects/워크스페이스", "cat_00000000-0000-4000-8000-000000000006",
		strings.Repeat("folder/", 4096) + "work",
	}
	for ch := range rune(256) {
		inputs = append(inputs, string(ch))
	}
	for _, ch := range []rune{0x1680, 0x180e, 0x2000, 0x200a, 0x200b, 0x2028, 0x2029, 0x202f, 0x205f, 0x3000, 0xfeff, 0xff00} {
		inputs = append(inputs, string(ch))
	}
	for source := range patterns {
		actual, err := compileSchemaPattern(source)
		if err != nil {
			t.Fatalf("compile %q: %v", source, err)
		}
		legacy := regexp2.MustCompile(source, regexp2.ECMAScript|regexp2.Unicode)
		for _, input := range inputs {
			for _, suffix := range []string{"", "\n", "\r\n"} {
				value := input + suffix
				want, err := legacy.MatchString(value)
				if err != nil || actual.MatchString(value) != want {
					t.Errorf("match for pattern %q and input %.80q differs from legacy result %t: %v", source, value, want, err)
				}
			}
		}
	}
}
