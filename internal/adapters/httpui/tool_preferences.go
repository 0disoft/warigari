package httpui

import (
	"encoding/json"
	"net/http"
	"runtime"
	"warigari/internal/application"
)

const toolPreferencesFile = "tool-preferences.json"

func (s *Server) currentToolPreferences() ToolPreferences {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.toolPrefsLoaded {
		return s.toolPrefs
	}
	prefs := defaultToolPreferences()
	if s.sessionCache != nil {
		if data, err := readSessionFile(s.sessionCache, toolPreferencesFile); err == nil {
			var stored ToolPreferences
			if json.Unmarshal(data, &stored) == nil {
				if isSupportedToolPreference(runtime.GOOS, "terminal", stored.Terminal) && stored.Terminal != "" {
					prefs.Terminal = stored.Terminal
				}
				if isSupportedToolPreference(runtime.GOOS, "editor", stored.Editor) && stored.Editor != "" {
					prefs.Editor = stored.Editor
				}
			}
		}
	}
	s.toolPrefs = prefs
	s.toolPrefsLoaded = true
	return prefs
}

func (s *Server) updateToolPreferences(prefs ToolPreferences) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.sessionCache != nil {
		data, err := json.Marshal(prefs)
		if err != nil {
			return err
		}
		temporary := ".tool-preferences-" + secret()
		if err := createSessionFile(s.sessionCache, temporary, data); err != nil {
			return err
		}
		defer s.sessionCache.Remove(temporary)
		if err := s.sessionCache.Rename(temporary, toolPreferencesFile); err != nil {
			return err
		}
	}
	s.toolPrefs = prefs
	s.toolPrefsLoaded = true
	return nil
}

func (s *Server) toolPreferencesHandler(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		prefs := s.currentToolPreferences()
		s.write(w, 200, application.Success(application.ID("req"), ToolPreferencesView{
			Terminal:  prefs.Terminal,
			Editor:    prefs.Editor,
			Terminals: availableToolOptions(runtime.GOOS, "terminal"),
			Editors:   availableToolOptions(runtime.GOOS, "editor"),
		}))
	case http.MethodPut:
		var body struct {
			Terminal string `json:"terminal"`
			Editor   string `json:"editor"`
		}
		if !s.decode(w, r, &body) {
			return
		}
		current := s.currentToolPreferences()
		if body.Terminal != "" {
			if !isSupportedToolPreference(runtime.GOOS, "terminal", body.Terminal) {
				s.fail(w, 400, "INVALID_ARGUMENT", "Select a supported terminal application.")
				return
			}
			current.Terminal = body.Terminal
		}
		if body.Editor != "" {
			if !isSupportedToolPreference(runtime.GOOS, "editor", body.Editor) {
				s.fail(w, 400, "INVALID_ARGUMENT", "Select a supported editor application.")
				return
			}
			current.Editor = body.Editor
		}
		if err := s.updateToolPreferences(current); err != nil {
			s.fail(w, http.StatusServiceUnavailable, "IO_FAILED", "The tool preferences could not be saved.")
			return
		}
		s.write(w, 200, application.Success(application.ID("req"), ToolPreferencesView{
			Terminal:  current.Terminal,
			Editor:    current.Editor,
			Terminals: availableToolOptions(runtime.GOOS, "terminal"),
			Editors:   availableToolOptions(runtime.GOOS, "editor"),
		}))
	default:
		s.fail(w, 405, "INVALID_ARGUMENT", "Use GET or PUT for tool preferences.")
	}
}
