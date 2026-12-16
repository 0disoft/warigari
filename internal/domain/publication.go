package domain

import (
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

type PublicationMetadata struct {
	Description  string   `json:"description,omitempty"`
	Homepage     string   `json:"homepage,omitempty"`
	Topics       []string `json:"topics,omitempty"`
	SkipMetadata bool     `json:"skipMetadata,omitempty"`
}

var publicationTopic = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,49}$`)

func (m PublicationMetadata) Normalize() (PublicationMetadata, error) {
	if m.SkipMetadata {
		if m.Description != "" || m.Homepage != "" || len(m.Topics) != 0 {
			return m, Fail("INVALID_ARGUMENT", "Choose either GitHub metadata or explicit metadata skipping.")
		}
		return PublicationMetadata{SkipMetadata: true}, nil
	}
	hasControl := func(r rune) bool {
		return unicode.IsControl(r) || r == '\u2028' || r == '\u2029'
	}
	if strings.IndexFunc(m.Description, hasControl) >= 0 {
		return m, Fail("INVALID_ARGUMENT", "Enter a single-line GitHub description.")
	}
	m.Description = strings.TrimSpace(m.Description)
	if m.Description == "" || utf8.RuneCountInString(m.Description) > 350 {
		return m, Fail("INVALID_ARGUMENT", "Enter a GitHub description of 1 to 350 characters.")
	}
	m.Homepage = strings.TrimSpace(m.Homepage)
	homepage, err := url.Parse(m.Homepage)
	if len(m.Homepage) > 2048 || strings.Contains(m.Homepage, "\\") ||
		strings.IndexFunc(m.Homepage, func(r rune) bool { return hasControl(r) || unicode.IsSpace(r) }) >= 0 ||
		err != nil || (homepage.Scheme != "http" && homepage.Scheme != "https") || homepage.Hostname() == "" || homepage.User != nil {
		return m, Fail("INVALID_ARGUMENT", "Enter a complete HTTP or HTTPS homepage URL without credentials, up to 2048 bytes.")
	}
	// Match the execution schema without rewriting the path or query.
	m.Homepage = homepage.Scheme + m.Homepage[len(homepage.Scheme):]
	if len(m.Topics) == 0 || len(m.Topics) > 20 {
		return m, Fail("INVALID_ARGUMENT", "Enter 1 to 20 GitHub topics.")
	}
	m.Topics = slices.Clone(m.Topics)
	slices.Sort(m.Topics)
	for i, topic := range m.Topics {
		if !publicationTopic.MatchString(topic) || (i > 0 && m.Topics[i-1] == topic) {
			return m, Fail("INVALID_ARGUMENT", "Use distinct GitHub topics of up to 50 lowercase letters, digits, or hyphens, starting with a letter or digit.")
		}
	}
	return m, nil
}

func (m PublicationMetadata) Equal(other PublicationMetadata) bool {
	return m.Description == other.Description && m.Homepage == other.Homepage &&
		m.SkipMetadata == other.SkipMetadata && slices.Equal(m.Topics, other.Topics)
}
