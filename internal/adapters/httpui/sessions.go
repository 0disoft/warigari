package httpui

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"runtime"
	"strconv"
	"strings"
	"time"
)

type session struct {
	CSRF    string    `json:"csrf"`
	Expires time.Time `json:"expires"`
}

const sessionIdleTimeout = 2 * time.Hour

func openSessionCache(directory string) (*os.Root, error) {
	if err := os.MkdirAll(directory, 0700); err != nil {
		return nil, err
	}
	return openExistingSessionCache(directory)
}

func openExistingSessionCache(directory string) (*os.Root, error) {
	info, err := os.Lstat(directory)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || (runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0) {
		return nil, fmt.Errorf("the UI session cache must be a private directory")
	}
	return os.OpenRoot(directory)
}

func readSessionFile(root *os.Root, name string) ([]byte, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > 4096 {
		return nil, fmt.Errorf("invalid UI session file")
	}
	return root.ReadFile(name)
}

func createSessionFile(root *os.Root, name string, data []byte) error {
	file, err := root.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	_, writeErr := file.Write(data)
	if writeErr == nil {
		writeErr = file.Sync()
	}
	if err := errors.Join(writeErr, file.Close()); err != nil {
		_ = root.Remove(name)
		return err
	}
	return nil
}

func preferredPort(root *os.Root) (int, error) {
	data, err := readSessionFile(root, "port")
	if errors.Is(err, fs.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	port, err := strconv.Atoi(string(data))
	if err != nil || port < 1 || port > 65535 {
		return 0, fmt.Errorf("the remembered UI port is invalid")
	}
	return port, nil
}

func (s *Server) sessionFile(value string) string {
	sum := sha256.Sum256([]byte(value))
	return "session-" + s.port + "-" + hex.EncodeToString(sum[:]) + ".json"
}

// The caller holds the server mutex while authenticating, issuing or revoking.
func (s *Server) getSession(value string) (session, bool) {
	name := s.sessionFile(value)
	current, found := s.sessions[name]
	if s.sessionCache != nil {
		raw, err := readSessionFile(s.sessionCache, name)
		found = err == nil && json.Unmarshal(raw, &current) == nil
	}
	return current, found && len(current.CSRF) == 43 && s.now().Before(current.Expires)
}

func (s *Server) saveSession(value string, current session, replace bool) error {
	name := s.sessionFile(value)
	if s.sessionCache == nil {
		s.sessions[name] = current
		return nil
	}
	raw, err := json.Marshal(current)
	if err != nil {
		return err
	}
	if !replace {
		return createSessionFile(s.sessionCache, name, raw)
	}
	temporary := ".session-renew-" + secret()
	if err := createSessionFile(s.sessionCache, temporary, raw); err != nil {
		return err
	}
	defer s.sessionCache.Remove(temporary)
	return s.sessionCache.Rename(temporary, name)
}

func (s *Server) revokeSession(value string) error {
	name := s.sessionFile(value)
	if s.sessionCache != nil {
		if err := s.sessionCache.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	delete(s.sessions, name)
	return nil
}

func (s *Server) pruneSessions() {
	entries, err := fs.ReadDir(s.sessionCache.FS(), ".")
	if err != nil {
		return
	}
	prefix := "session-" + s.port + "-"
	for _, entry := range entries {
		name := entry.Name()
		digest, ok := strings.CutPrefix(name, prefix)
		if !ok {
			continue
		}
		digest, ok = strings.CutSuffix(digest, ".json")
		if !ok || len(digest) != 64 {
			continue
		}
		if _, err := hex.DecodeString(digest); err != nil {
			continue
		}
		raw, err := readSessionFile(s.sessionCache, name)
		var record session
		if err == nil && json.Unmarshal(raw, &record) == nil && !s.now().Before(record.Expires) {
			_ = s.sessionCache.Remove(name)
		}
	}
}
