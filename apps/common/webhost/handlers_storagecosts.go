package webhost

import (
	"errors"
	"net/http"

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
