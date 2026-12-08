package httpui

type loginStartupStatus struct {
	Source   string              `json:"source"`
	State    string              `json:"state"`
	Entries  []loginStartupEntry `json:"entries,omitempty"`
	Timeline *loginTimeline      `json:"timeline,omitempty"`
}

type loginStartupEntry struct {
	Name    string `json:"name"`
	Enabled bool   `json:"enabled"`
}

func summarizeLoginStartup(source string, entries []loginStartupEntry) loginStartupStatus {
	status := loginStartupStatus{Source: source, State: "not-found", Entries: entries}
	enabled := 0
	for _, entry := range entries {
		if entry.Enabled {
			enabled++
		}
	}
	switch {
	case enabled > 1:
		status.State = "multiple"
	case enabled == 1:
		status.State = "enabled"
	case len(entries) > 0:
		status.State = "disabled"
	}
	return status
}
