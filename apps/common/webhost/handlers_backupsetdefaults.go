package webhost

import (
	"net/http"
	"time"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/service"
)

func (h *handlers) getNewBackupSetDefaults(w http.ResponseWriter, r *http.Request) {
	defaults, err := h.backend.NewBackupSetDefaults(r.Context())
	if err != nil {
		h.internalError(w, r, "INTERNAL", "failed to read the defaults a new backup set starts from", err)
		return
	}
	writeNewBackupSetDefaults(w, defaults)
}

func (h *handlers) getFirstRunBackupSetDefaults(w http.ResponseWriter, r *http.Request) {
	defaults, err := service.AllNewSetDefaults(nil)
	if err != nil {
		h.internalError(w, r, "INTERNAL", "failed to read the defaults a new backup set starts from", err)
		return
	}
	writeNewBackupSetDefaults(w, defaults)
}

func writeNewBackupSetDefaults(w http.ResponseWriter, defaults []service.NewSetDefaults) {
	resp := apicontract.NewBackupSetDefaultsResponse{Defaults: make([]apicontract.NewBackupSetDefaults, 0, len(defaults))}
	for _, d := range defaults {
		resp.Defaults = append(resp.Defaults, apicontract.NewBackupSetDefaults{
			RemoteType:                           d.RemoteType,
			Backend:                              d.Backend,
			BoundedListing:                       d.BoundedListing,
			Engine:                               string(d.Engine),
			EngineReason:                         d.EngineReason,
			SourceConsistency:                    string(d.SourceConsistency),
			VerificationLevel:                    string(d.VerificationLevel),
			VerificationSamplePercent:            d.VerificationSamplePercent,
			VerificationFullEverySeconds:         int64(d.VerificationFullEvery / time.Second),
			VerificationRestoreDrillEverySeconds: int64(d.VerificationRestoreDrillEvery / time.Second),
		})
	}
	writeJSON(w, http.StatusOK, resp)
}
