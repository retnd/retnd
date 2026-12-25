package webhost

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/service"
)

type DrivesBackend interface {
	Drives(ctx context.Context) (apicontract.DrivesResponse, error)
}

var _ DrivesBackend = (*service.BackupService)(nil)

type DrivesSettingsBackend interface {
	DrivesSettings(ctx context.Context) (apicontract.DrivesSettings, error)
	UpdateDrivesSettings(ctx context.Context, req apicontract.UpdateDrivesSettingsRequest) (apicontract.DrivesSettings, error)
}

var _ DrivesSettingsBackend = (*service.BackupService)(nil)

const maxDrivesSettingsBodyBytes = 64 << 10

type drivesMetricsSource interface {
	DrivesMetrics(ctx context.Context) string
}

func (h *handlers) listDrives(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	b, ok := h.backend.(DrivesBackend)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "NOT_CONFIGURED", "this deployment cannot read its drives")
		return
	}
	got, err := b.Drives(r.Context())
	if err != nil {
		h.internalError(w, r, "INTERNAL", "failed to read the drives", err)
		return
	}
	writeJSON(w, http.StatusOK, got)
}

func (h *handlers) getDrivesSettings(w http.ResponseWriter, r *http.Request) {
	b, ok := h.backend.(DrivesSettingsBackend)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "NOT_CONFIGURED", "this deployment cannot keep drive settings")
		return
	}
	got, err := b.DrivesSettings(r.Context())
	if err != nil {
		h.internalError(w, r, "INTERNAL", "failed to read the drive settings", err)
		return
	}
	writeJSON(w, http.StatusOK, got)
}

func (h *handlers) updateDrivesSettings(w http.ResponseWriter, r *http.Request) {
	b, ok := h.backend.(DrivesSettingsBackend)
	if !ok {
		writeError(w, http.StatusServiceUnavailable, "NOT_CONFIGURED", "this deployment cannot keep drive settings")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxDrivesSettingsBodyBytes)
	var req apicontract.UpdateDrivesSettingsRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeDecodeError(w, err, maxDrivesSettingsBodyBytes)
		return
	}
	got, err := b.UpdateDrivesSettings(r.Context(), req)
	switch {
	case errors.Is(err, service.ErrInvalidRequest):
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", err.Error())
	case errors.Is(err, service.ErrConfigNotFileBacked):
		writeError(w, http.StatusServiceUnavailable, "NOT_CONFIGURED", "this deployment has no configuration file to keep drive settings in")
	case err != nil:
		h.internalError(w, r, "INTERNAL", "failed to write the drive settings", err)
	default:
		writeJSON(w, http.StatusOK, got)
	}
}
