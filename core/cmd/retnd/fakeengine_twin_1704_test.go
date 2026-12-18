package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/service"
)

func (e *fakeEngine) serveTwin(w http.ResponseWriter, r *http.Request, path string) bool {
	if r.Method != http.MethodPost || !strings.HasPrefix(path, "/backup-sets/") || !strings.HasSuffix(path, "/twin") {
		return false
	}

	var body apicontract.TwinBackupSetRequest
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		refuse(w, http.StatusBadRequest, apicontract.ErrorCodeInvalidRequest, "unreadable body")
		return true
	}
	twin, err := e.svc.TwinBackupSet(r.Context(), service.TwinBackupSetRequest{
		SourceID:         strings.TrimSuffix(strings.TrimPrefix(path, "/backup-sets/"), "/twin"),
		Name:             body.Name,
		RepositoryDomain: body.RepositoryDomain,
		Apply:            body.Apply,
	})
	if err != nil {
		switch {
		case errors.Is(err, service.ErrTwinSourceNotWalkable):
			refuse(w, http.StatusConflict, apicontract.ErrorCodeBackupSetTwinSourceNotWalkable, err.Error())
		case errors.Is(err, service.ErrIncrementalEngineDisabled):
			refuse(w, http.StatusConflict, apicontract.ErrorCodeIncrementalEngineDisabled, err.Error())
		default:
			refuseServiceError(w, "twin", err)
		}
		return true
	}
	writeJSON(w, http.StatusOK, backupSetTwinToWire(twin))
	return true
}
