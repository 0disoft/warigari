package httpui

import (
	"net/http"
	"path/filepath"
	"testing"
	"time"
)

func TestCatalogUploadQuietPeriodRestartsForNewRevision(t *testing.T) {
	now := time.Now()
	var schedule catalogUploadSchedule
	if schedule.ready("first", now) || schedule.ready("first", now.Add(30*time.Second)) {
		t.Fatal("first revision uploaded before its delay")
	}
	edited := now.Add(45 * time.Second)
	if schedule.ready("second", edited) || schedule.ready("second", now.Add(catalogUploadQuietPeriod)) {
		t.Fatal("editing did not restart the quiet period")
	}
	if !schedule.ready("second", edited.Add(catalogUploadQuietPeriod)) {
		t.Fatal("the stable revision did not become eligible")
	}
	schedule.due = time.Time{}
	if schedule.ready("second", edited.Add(2*catalogUploadQuietPeriod)) {
		t.Fatal("a completed or conflicted revision was retried without a change")
	}
}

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
		{cookie, csrf, body, http.StatusConflict},
	} {
		response := request(server, http.MethodPut, endpoint, tc.body, testOrigin, tc.cookie, tc.csrf)
		if response.Code != tc.status {
			t.Fatalf("automatic upload consent: got %d, want %d: %s", response.Code, tc.status, response.Body)
		}
	}
}
