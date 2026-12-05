package httpui

import (
	"net/http"
	"net/url"

	"warigari/internal/adapters/storage"
)

func (s *Server) operationHistory(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		s.fail(w, 405, "INVALID_ARGUMENT", "Use GET to read operation history.")
		return
	}
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || len(r.URL.RawQuery) > 4096 {
		s.fail(w, 400, "INVALID_ARGUMENT", "Invalid operation history query.")
		return
	}
	for key, values := range query {
		switch key {
		case "cursor", "focus", "search", "from", "until":
			if len(values) == 1 && len(values[0]) <= 512 {
				continue
			}
		case "alias":
			if len(values) <= 100 {
				continue
			}
		}
		s.fail(w, 400, "INVALID_ARGUMENT", "Invalid operation history filter.")
		return
	}
	s.writeCommandResult(w, s.app.HistoryPage(r.Context(), storage.HistoryQuery{
		Cursor: query.Get("cursor"), Focus: query.Get("focus"), Search: query.Get("search"),
		From: query.Get("from"), Until: query.Get("until"), Aliases: query["alias"],
	}))
}
