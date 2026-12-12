package httpui

import (
	"net/http"
	"path/filepath"
	"testing"
)

func TestCatalogUploadConsentRequiresLocalSessionAndCurrentConnection(t *testing.T) {
	t.Setenv("WARIGARI_DATA_DIR", filepath.Join(t.TempDir(), "data"))
	server := fixture(t)
	cookie, csrf := login(t, server)
	const endpoint = "/api/v1/auto-upload"
	const body = `{"connection":"old-catalog","enabled":true}`
	for _, tc := range []struct {
		cookie *http.Cookie
		csrf   string
		body   string
		status int
	}{
		{nil, "", body, http.StatusUnauthorized},
		{cookie, "", body, http.StatusForbidden},
		{cookie, csrf, `{"connection":"old-catalog"}`, http.StatusBadRequest},
		{cookie, csrf, `{"connection":"old-catalog","Enabled":true}`, http.StatusBadRequest},
		{cookie, csrf, `{"connection":"old-catalog","enabled":false,"Enabled":true}`, http.StatusBadRequest},
		{cookie, csrf, body, http.StatusConflict},
	} {
		response := request(server, http.MethodPut, endpoint, tc.body, testOrigin, tc.cookie, tc.csrf)
		if response.Code != tc.status {
			t.Fatalf("automatic upload consent: got %d, want %d: %s", response.Code, tc.status, response.Body)
		}
	}
}
