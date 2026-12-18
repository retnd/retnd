package main

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/service"
)

func (e *fakeEngine) serveRepositoryPassphrase(w http.ResponseWriter, r *http.Request, path string) bool {
	if r.Method != http.MethodPost {
		return false
	}
	switch {
	case path == "/repositories":
		var body apicontract.CreateRepositoryDomainRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			refuse(w, http.StatusBadRequest, apicontract.ErrorCodeInvalidRequest, "unreadable body")
			return true
		}
		created, err := e.svc.CreateRepositoryDomain(r.Context(), service.CreateRepositoryDomainRequest{
			ID:                 body.ID,
			Description:        body.Description,
			Isolation:          body.Isolation,
			GeneratePassphrase: body.GeneratePassphrase,
			Passphrase:         passphraseReferenceOf(body.Passphrase),
			Location:           body.Location,
			MaintenanceOwner:   body.MaintenanceOwner,
			Medium:             body.Medium,
		})
		if err != nil {
			refuseRepositoryPassphrase(w, err)
			return true
		}
		writeJSON(w, http.StatusCreated, service.RepositoryHealthWire(created))
		return true
	case strings.HasPrefix(path, "/repositories/") && strings.HasSuffix(path, "/passphrase/export"):
		domain := strings.TrimSuffix(strings.TrimPrefix(path, "/repositories/"), "/passphrase/export")
		var body apicontract.ExportRepositoryPassphraseRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			refuse(w, http.StatusBadRequest, apicontract.ErrorCodeInvalidRequest, "unreadable body")
			return true
		}
		got, err := e.svc.ExportRepositoryPassphrase(r.Context(), domain, body.Destination)
		if err != nil {
			refuseRepositoryPassphrase(w, err)
			return true
		}
		writeJSON(w, http.StatusOK, service.RepositoryPassphraseCustodyWire(got))
		return true
	case strings.HasPrefix(path, "/repositories/") && strings.HasSuffix(path, "/passphrase/confirm-export"):
		domain := strings.TrimSuffix(strings.TrimPrefix(path, "/repositories/"), "/passphrase/confirm-export")
		got, err := e.svc.ConfirmRepositoryPassphraseExport(r.Context(), domain)
		if err != nil {
			refuseRepositoryPassphrase(w, err)
			return true
		}
		writeJSON(w, http.StatusOK, service.RepositoryPassphraseCustodyWire(got))
		return true
	}
	return false
}

func passphraseReferenceOf(ref apicontract.RepositoryPassphraseReference) service.RepositoryPassphraseRef {
	return service.RepositoryPassphraseRef{File: ref.File, Env: ref.Env, Command: ref.Command}
}

func refuseRepositoryPassphrase(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, service.ErrRepositoryDomainNotFound):
		refuse(w, http.StatusNotFound, apicontract.ErrorCodeRepositoryDomainNotFound, err.Error())
	case errors.Is(err, service.ErrRepositorySecretsDirectoryUnsafe):
		refuse(w, http.StatusConflict, apicontract.ErrorCodeRepositorySecretsDirectoryUnsafe, err.Error())
	case errors.Is(err, service.ErrRepositoryPassphraseExists):
		refuse(w, http.StatusConflict, apicontract.ErrorCodeRepositoryPassphraseExists, err.Error())
	case errors.Is(err, service.ErrRepositoryPassphraseNotGenerated):
		refuse(w, http.StatusConflict, apicontract.ErrorCodeRepositoryPassphraseNotGenerated, err.Error())
	case errors.Is(err, service.ErrRepositoryPassphraseNotExported):
		refuse(w, http.StatusConflict, apicontract.ErrorCodeRepositoryPassphraseNotExported, err.Error())
	case errors.Is(err, service.ErrRepositoryDomainExists):
		refuse(w, http.StatusConflict, apicontract.ErrorCodeRepositoryDomainExists, err.Error())
	case errors.Is(err, service.ErrIncrementalEngineDisabled):
		refuse(w, http.StatusConflict, apicontract.ErrorCodeIncrementalEngineDisabled, err.Error())
	case errors.Is(err, service.ErrInvalidRequest):
		refuse(w, http.StatusBadRequest, apicontract.ErrorCodeInvalidRequest, err.Error())
	default:
		refuse(w, http.StatusInternalServerError, apicontract.ErrorCodeInternal, "an internal error occurred")
	}
}
