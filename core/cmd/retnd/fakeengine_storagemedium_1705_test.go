package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/service"
)

func (e *fakeEngine) serveStorageMediumWrites(w http.ResponseWriter, r *http.Request, path string) bool {
	id, ok := strings.CutPrefix(path, "/storage-mediums/")
	if !ok || id == "" || strings.Contains(id, "/") {
		return false
	}
	switch r.Method {
	case http.MethodDelete:
		if err := e.svc.RemoveStorageMedium(r.Context(), id); err != nil {
			refuseStorageMediumWrite(w, err)
			return true
		}
		w.WriteHeader(http.StatusNoContent)
		return true
	case http.MethodPut:
		var body apicontract.StorageMediumRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			refuse(w, http.StatusBadRequest, apicontract.ErrorCodeInvalidRequest, "unreadable body")
			return true
		}
		got, err := e.svc.UpdateStorageMedium(r.Context(), service.StorageMediumSpec{
			ID:                 id,
			Type:               body.Type,
			Region:             body.Region,
			Endpoint:           body.Endpoint,
			Bucket:             body.Bucket,
			Prefix:             body.Prefix,
			StorageClass:       body.StorageClass,
			UploadVerification: body.UploadVerification,
			Credentials: service.StorageMediumCredentials{
				ID:      body.Credentials.CredentialsID,
				File:    body.Credentials.File,
				Env:     body.Credentials.Env,
				Command: body.Credentials.Command,
			},
			SkipConnectionCheck: body.SkipConnectionCheck,
		})
		if err != nil {
			refuseStorageMediumWrite(w, err)
			return true
		}
		writeJSON(w, http.StatusOK, service.StorageMediumWire(got))
		return true
	}
	return false
}

func refuseStorageMediumWrite(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, service.ErrStorageMediumInUse):
		refuse(w, http.StatusConflict, apicontract.ErrorCodeMediumInUse, err.Error())
	case errors.Is(err, service.ErrMediumNotFound):
		refuse(w, http.StatusNotFound, apicontract.ErrorCodeMediumNotFound, err.Error())
	default:
		refuseServiceError(w, "storageMediumWrite", err)
	}
}
