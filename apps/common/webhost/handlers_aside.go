package webhost

import (
	"errors"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/retnd/retnd/core/service"
)

type asideFileResponse struct {
	Name    string `json:"name"`
	Path    string `json:"path"`
	Bytes   int64  `json:"bytes"`
	MovedAt string `json:"moved_at"`
}

type listAsideFilesResponse struct {
	Files []asideFileResponse `json:"files"`
}

func (h *handlers) listAsideFiles(w http.ResponseWriter, r *http.Request) {
	files, err := h.backend.ListAsideFiles(r.Context(), backupSetIDFrom(r))
	if err != nil {
		h.writeAsideError(w, r, err, "failed to list the backup set's aside files")
		return
	}
	resp := listAsideFilesResponse{Files: make([]asideFileResponse, 0, len(files))}
	for _, f := range files {
		resp.Files = append(resp.Files, asideFileResponse{Name: f.Name, Path: f.Path, Bytes: f.Bytes, MovedAt: f.MovedAt.UTC().Format(time.RFC3339)})
	}
	writeJSON(w, http.StatusOK, resp)
}

func (h *handlers) removeAsideFile(w http.ResponseWriter, r *http.Request) {
	if err := h.backend.RemoveAsideFile(r.Context(), backupSetIDFrom(r), chi.URLParam(r, "name")); err != nil {
		h.writeAsideError(w, r, err, "failed to remove the aside file")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *handlers) writeAsideError(w http.ResponseWriter, r *http.Request, err error, fallback string) {
	switch {
	case errors.Is(err, service.ErrBackupSetNotFound):
		writeError(w, http.StatusNotFound, "BACKUP_SET_NOT_FOUND", "no such backup set")
	case errors.Is(err, service.ErrAsideFileNotFound):
		writeError(w, http.StatusNotFound, "ASIDE_FILE_NOT_FOUND", "no file of that name in this backup set's aside directory")
	case errors.Is(err, service.ErrInvalidRequest):
		writeError(w, http.StatusBadRequest, "INVALID_REQUEST", "that is not the name of a file in this backup set's aside directory")
	default:
		h.internalError(w, r, "INTERNAL", fallback, err)
	}
}
