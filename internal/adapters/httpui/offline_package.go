package httpui

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"time"
	"warigari/internal/application"
)

// Accept file bodies only. Neither client filenames nor package entries
// choose a server path. Re-verify the bytes on every preview and apply.
func (s *Server) offlinePackage(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || r.URL.RawQuery != "" {
		s.fail(w, 400, "INVALID_ARGUMENT", "Use POST with an offline package.")
		return
	}
	action := r.Header.Get("X-Warigari-Action")
	review := r.Header.Get("X-Warigari-Review")
	switch action {
	case "inspect", "compare":
		if review != "" {
			s.fail(w, 400, "INVALID_ARGUMENT", "Unexpected review.")
			return
		}
	case "import", "restore":
	default:
		s.fail(w, 400, "INVALID_ARGUMENT", "Choose inspect, import, restore or compare.")
		return
	}
	// These per-request deadlines cover large local uploads and verification.
	controller := http.NewResponseController(w)
	_ = controller.SetReadDeadline(time.Now().Add(15 * time.Minute))
	_ = controller.SetWriteDeadline(time.Now().Add(time.Hour))
	r.Body = http.MaxBytesReader(w, r.Body, 16<<30)
	reader, err := r.MultipartReader()
	if err != nil {
		s.fail(w, 400, "INVALID_ARGUMENT", "Choose a package.")
		return
	}
	dir, err := os.MkdirTemp("", "wrgr-upload-*")
	if err != nil {
		s.fail(w, 500, "IO_FAILED", "Temporary storage unavailable.")
		return
	}
	defer os.RemoveAll(dir)
	files := map[string]string{}
	for {
		part, err := reader.NextRawPart()
		if err == io.EOF {
			break
		}
		if err != nil {
			s.fail(w, 400, "INVALID_ARGUMENT", "Upload failed or exceeded 16 GiB.")
			return
		}
		key := part.FormName()
		if (key != "package" && key != "base") || files[key] != "" || part.FileName() == "" {
			s.fail(w, 400, "INVALID_ARGUMENT", "Choose one package and optionally one full base.")
			return
		}
		dst := filepath.Join(dir, key+".warigari")
		f, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			s.fail(w, 500, "IO_FAILED", "Cannot stage upload.")
			return
		}
		n, err := io.Copy(f, part)
		if closeErr := f.Close(); err != nil || closeErr != nil || n == 0 {
			s.fail(w, 400, "IO_FAILED", "Incomplete package upload.")
			return
		}
		files[key] = dst
	}
	s.writeCommandResult(w, s.app.Transfer(r.Context(), application.ID("req"), application.TransferOptions{Action: action, File: files["package"], Base: files["base"], Review: review, Confirmed: review != ""}))
}
