package domain

import (
	"testing"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"
)

func TestFoldMatchesNormalizedUnicodeCaseFolding(t *testing.T) {
	check := func(input string) {
		t.Helper()
		want := norm.NFC.String(cases.Fold().String(norm.NFC.String(input)))
		if got := Fold(input); got != want {
			t.Fatalf("Fold(%q) = %q, want %q", input, got, want)
		}
	}
	for i := 0; i < 128; i++ {
		check("Dev/" + string(rune(i)) + "/repo")
	}
	for _, input := range []string{"", ".GIT", "Dev/프로젝트", "Straße", "E\u0301", "İ", "Σς", "a\xffZ"} {
		check(input)
	}
}
