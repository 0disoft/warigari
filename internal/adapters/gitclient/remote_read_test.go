package gitclient

import "testing"

func TestRemoteReadFailureDistinguishesAuthenticationFromConnectivity(t *testing.T) {
	for message, code := range map[string]string{
		"fatal: authentication failed":                                   "AUTH_REQUIRED",
		"git@gitlab.com: permission denied (publickey).":                 "AUTH_REQUIRED",
		"fatal: unable to access: the requested url returned error: 401": "AUTH_REQUIRED",
		"fatal: unable to access: failed to connect to github.com":       "NETWORK_FAILED",
		"ssh: connect to host gitlab.com: network is unreachable":        "NETWORK_FAILED",
		"remote: repository not found":                                   "GIT_FAILED",
		"fatal: unable to access: the requested url returned error: 403": "GIT_FAILED",
	} {
		if got := remoteReadFailure(message); got != code {
			t.Errorf("%q = %s, want %s", message, got, code)
		}
	}
}
