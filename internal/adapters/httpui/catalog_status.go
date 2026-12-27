package httpui

import (
	"context"
	"errors"
	"io/fs"
	"net/http"
	"time"

	"warigari/internal/adapters/storage"
	"warigari/internal/application"
)

const catalogStatusEndpoint = "/api/v1/control/catalog-status"

type CatalogAutomationStatus struct {
	Availability       string                            `json:"availability"`
	InstanceID         string                            `json:"instanceId,omitempty"`
	Download           catalogDownloadStatus             `json:"download"`
	Upload             application.CatalogUploadActivity `json:"upload"`
	HistoryUnavailable bool                              `json:"historyUnavailable,omitempty"`
}

type catalogDownloadStatus struct {
	application.CatalogAutomationIssue
	State       string               `json:"state"`
	Checking    bool                 `json:"checking"`
	NextCheckAt *time.Time           `json:"nextCheckAt,omitempty"`
	LastCheck   *storage.CheckRecord `json:"lastCheck,omitempty"`
}

func (s *Server) catalogAutomationStatus(ctx context.Context) CatalogAutomationStatus {
	live := s.catalogView(ctx, s.autoSyncStatus(), true)
	download := catalogDownloadStatus{
		State: live.State, Checking: live.Checking, NextCheckAt: live.NextCheckAt, CatalogAutomationIssue: live.CatalogAutomationIssue,
	}
	if live.LastAttempt != nil {
		c := live.LastAttempt.Legacy()
		download.LastCheck = &c
	} else if live.State == "disabled" && len(live.Checks) > 0 {
		c := live.Checks[0].Legacy()
		download.LastCheck = &c
	}
	if live.Upload.State == "" {
		live.Upload.State = "waiting"
	}
	return CatalogAutomationStatus{Availability: "live", InstanceID: live.InstanceID, Download: download, Upload: live.Upload, HistoryUnavailable: live.HistoryWriteFailed}
}

// QueryCatalogAutomation reads live status for this profile or returns saved
// evidence with no future schedule when a compatible worker cannot be reached.
func QueryCatalogAutomation(ctx context.Context, app *application.Service) (CatalogAutomationStatus, error) {
	availability := "offline"
	cache, info, err := loadInstance(app)
	if err == nil {
		defer cache.Close()
		live, err := callControl[CatalogAutomationStatus](ctx, info, http.MethodGet, catalogStatusEndpoint)
		if !errors.Is(err, errNoControlListener) {
			return live, err
		}
		server, err := callControl[InstanceStatus](ctx, info, http.MethodGet, "/api/v1/control/status")
		if err != nil && !errors.Is(err, errNoControlListener) {
			return CatalogAutomationStatus{}, err
		}
		if server.Running {
			availability = "unsupported"
		}
	} else if !errors.Is(err, fs.ErrNotExist) {
		return CatalogAutomationStatus{}, err
	}

	preference, err := app.CatalogAutoUpload(ctx)
	if err != nil {
		return CatalogAutomationStatus{}, err
	}
	status := CatalogAutomationStatus{
		Availability: availability,
		Download:     catalogDownloadStatus{State: "unavailable"},
		Upload:       application.CatalogUploadActivity{CatalogAutoUpload: preference, State: "off"},
	}
	if preference.Enabled {
		status.Upload.State = "unavailable"
	}
	history, err := app.ReadCheckHistory(ctx)
	if ctx.Err() != nil {
		return CatalogAutomationStatus{}, ctx.Err()
	}
	status.HistoryUnavailable = err != nil
	if len(history.Catalog) != 0 {
		c := history.Catalog[0].Legacy()
		status.Download.LastCheck = &c
	}
	return status, nil
}
