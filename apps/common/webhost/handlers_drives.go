package webhost

import (
	"context"
	"net/http"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/service"
)

type DrivesBackend interface {
	Drives(ctx context.Context) (apicontract.DrivesResponse, error)
}

var _ DrivesBackend = (*service.BackupService)(nil)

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
