package gitremote

import (
	"net/url"
	"regexp"
	"strings"
)

var serverLabel = regexp.MustCompile("^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$")
var serverSegment = regexp.MustCompile("^[a-zA-Z0-9_][a-zA-Z0-9_.-]{0,99}$")

// PrivateHTTPS requires a separately specified host. No credentials,
// redirects, alternate ports, query strings or encoded paths.
func PrivateHTTPS(host, raw string) bool {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Host != host || u.User != nil || len(host) > 253 || len(raw) > 1024 || raw != "https://"+host+u.Path {
		return false
	}
	for label := range strings.SplitSeq(host, ".") {
		if !serverLabel.MatchString(label) {
			return false
		}
	}
	parts := strings.Split(strings.TrimSuffix(strings.TrimPrefix(u.Path, "/"), ".git"), "/")
	if len(parts) < 2 {
		return false
	}
	for _, p := range parts {
		if !serverSegment.MatchString(p) || strings.HasSuffix(p, ".") {
			return false
		}
	}
	return true
}
