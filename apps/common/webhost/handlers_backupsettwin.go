package webhost

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/service"
)

const maxTwinBodyBytes = 1 << 14

type backupSetTwinResponse struct {
	SourceID         string                          `json:"source_id"`
	TwinID           string                          `json:"twin_id"`
	RepositoryDomain string                          `json:"repository_domain"`
	Applied          bool                            `json:"applied"`
	Carries          []apicontract.BackupSetTwinItem `json:"carries"`
	CannotCarry      []apicontract.BackupSetTwinItem `json:"cannot_carry"`
	FirstRun         string                          `json:"first_run"`
	ArtifactsStaying int                             `json:"artifacts_staying"`
	Created          *backupSetResponse              `json:"created,omitempty"`
}

func twinItemsToWire(items []service.TwinItem) []apicontract.BackupSetTwinItem {
	out := make([]apicontract.BackupSetTwinItem, 0, len(items))
	for _, item := range items {
		out = append(out, apicontract.BackupSetTwinItem{Key: item.Key, Detail: item.Detail})
	}
	return out
}

func (h *handlers) twinBackupSet(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxTwinBodyBytes)

	var body apicontract.TwinBackupSetRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeDecodeError(w, err, maxTwinBodyBytes)

		return
	}

	twin, err := h.backend.TwinBackupSet(r.Context(), service.TwinBackupSetRequest{
		SourceID:         chi.URLParam(r, "source") + "/" + chi.URLParam(r, "set"),
		Name:             body.Name,
		RepositoryDomain: body.RepositoryDomain,
		Apply:            body.Apply,
	})
	if err != nil {
		switch {
		case errors.Is(err, service.ErrBackupSetNotFound):
			writeError(w, http.StatusNotFound, "BACKUP_SET_NOT_FOUND", "no such backup set")
		case errors.Is(err, service.ErrTwinSourceNotWalkable):
			writeError(w, http.StatusConflict, "BACKUP_SET_TWIN_SOURCE_NOT_WALKABLE", err.Error())
		default:
			h.writeBackupSetError(w, r, err)
		}

		return
	}

	out := backupSetTwinResponse{
		SourceID:         twin.SourceID,
		TwinID:           twin.TwinID,
		RepositoryDomain: twin.RepositoryDomain,
		Applied:          twin.Applied,
		Carries:          twinItemsToWire(twin.Carries),
		CannotCarry:      twinItemsToWire(twin.CannotCarry),
		FirstRun:         twin.FirstRun,
		ArtifactsStaying: twin.ArtifactsStaying,
	}
	if twin.Created != nil {
		created := toBackupSetResponse(*twin.Created)
		out.Created = &created
	}
	writeJSON(w, http.StatusOK, out)
}
