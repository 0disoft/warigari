package domain

import (
	"errors"
	"slices"
	"strings"
	"testing"
)

func TestPublicationMetadataValidation(t *testing.T) {
	valid := PublicationMetadata{Description: "An example project", Homepage: "https://example.org/project", Topics: []string{"developer-tools", "cli"}}
	for _, tc := range []struct {
		name   string
		change func(*PublicationMetadata)
	}{
		{"empty description", func(m *PublicationMetadata) { m.Description = " " }},
		{"multiline description", func(m *PublicationMetadata) { m.Description = "First line\nSecond line" }},
		{"oversized description", func(m *PublicationMetadata) { m.Description = strings.Repeat("a", 351) }},
		{"relative homepage", func(m *PublicationMetadata) { m.Homepage = "/project" }},
		{"unsupported homepage scheme", func(m *PublicationMetadata) { m.Homepage = "ftp://example.org/project" }},
		{"homepage with user info", func(m *PublicationMetadata) { m.Homepage = "https://user@example.org/project" }},
		{"missing topics", func(m *PublicationMetadata) { m.Topics = nil }},
		{"duplicate topics", func(m *PublicationMetadata) { m.Topics = []string{"cli", "cli"} }},
		{"invalid topic name", func(m *PublicationMetadata) { m.Topics = []string{"Developer Tools"} }},
		{"skip with metadata", func(m *PublicationMetadata) { m.SkipMetadata = true }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			candidate := valid
			tc.change(&candidate)
			_, err := candidate.Normalize()
			var problem *Fault
			if !errors.As(err, &problem) || problem.Code != "INVALID_ARGUMENT" {
				t.Fatalf("expected invalid metadata, got %v", err)
			}
		})
	}
	normalized, err := valid.Normalize()
	if err != nil || !slices.Equal(normalized.Topics, []string{"cli", "developer-tools"}) ||
		!slices.Equal(valid.Topics, []string{"developer-tools", "cli"}) {
		t.Fatalf("metadata normalization changed the caller's topics: %+v, %+v, %v", normalized, valid, err)
	}
	skipped := PublicationMetadata{SkipMetadata: true}
	if normalized, err := skipped.Normalize(); err != nil || !normalized.Equal(skipped) {
		t.Fatalf("explicit skip was rejected: %+v, %v", normalized, err)
	}
}
