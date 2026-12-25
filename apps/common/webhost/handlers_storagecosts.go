package webhost

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/service"
)

func (h *handlers) getStorageCosts(w http.ResponseWriter, r *http.Request) {
	costs, err := h.backend.StorageCosts(r.Context(), r.URL.Query().Get("set"))
	if err != nil {
		if errors.Is(err, service.ErrBackupSetNotFound) {
			h.logRefusal(r, http.StatusNotFound, "BACKUP_SET_NOT_FOUND",
				writeError(w, http.StatusNotFound, "BACKUP_SET_NOT_FOUND", "no such backup set"), err)
			return
		}
		h.internalError(w, r, "INTERNAL", "the storage cost comparison could not be worked out", err)
		return
	}
	writeJSON(w, http.StatusOK, costs)
}

const maxStorageCostSettingsBodyBytes = 1 << 12

func (h *handlers) getStorageCostSettings(w http.ResponseWriter, r *http.Request) {
	s, err := h.backend.StorageCostSettings(r.Context())
	if err != nil {
		h.internalError(w, r, "INTERNAL", "the storage cost settings could not be read", err)
		return
	}
	writeJSON(w, http.StatusOK, s)
}

func (h *handlers) updateStorageCostSettings(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxStorageCostSettingsBodyBytes)
	var body apicontract.UpdateStorageCostSettingsRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeDecodeError(w, err, maxStorageCostSettingsBodyBytes)
		return
	}
	s, err := h.backend.UpdateStorageCostSettings(r.Context(), body)
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, s)
	case errors.Is(err, service.ErrInvalidRequest):
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", err.Error())
	case errors.Is(err, service.ErrConfigNotFileBacked):
		writeError(w, http.StatusServiceUnavailable, "NOT_CONFIGURED", "this deployment has no configuration file to keep storage cost settings in")
	default:
		h.internalError(w, r, "INTERNAL", "the storage cost settings could not be written", err)
	}
}
