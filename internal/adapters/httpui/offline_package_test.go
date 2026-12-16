package httpui

import (
	"bytes"
	"mime/multipart"
	"net/http/httptest"
	"testing"
)

func TestOfflineUploadBoundary(t *testing.T) {
	s := fixture(t)
	cookie, csrf := login(t, s)
	for _, tc := range []struct {
		action, key string
		auth        bool
		code        int
	}{{"inspect", "package", false, 403}, {"export", "package", true, 400}, {"inspect", "path", true, 400}, {"inspect", "package", true, 400}} {
		var body bytes.Buffer
		m := multipart.NewWriter(&body)
		file, err := m.CreateFormFile(tc.key, "../../never-use-this.warigari")
		if err != nil {
			t.Fatal(err)
		}
		file.Write([]byte("invalid"))
		m.Close()
		r := httptest.NewRequest("POST", testOrigin+"/api/v1/offline-package", &body)
		r.AddCookie(cookie)
		r.Header.Set("Origin", testOrigin)
		r.Header.Set("Content-Type", m.FormDataContentType())
		r.Header.Set("X-Warigari-Action", tc.action)
		if tc.auth {
			r.Header.Set("X-Warigari-CSRF", csrf)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		if w.Code != tc.code {
			t.Fatalf("%+v: %d %s", tc, w.Code, w.Body.String())
		}
	}
}
