package webhost

import (
	"net/http"
	"testing"

	"github.com/retnd/retnd/core/service"
)

func TestStorageCostSettings_WithoutAConfigFileAnswers503NotConfigured_1832(t *testing.T) {
	backend := &storageCostSettingsFake{syncFakeBackend: newSyncFakeBackend(), err: service.ErrConfigNotFileBacked}
	rec := patchStorageCostSettings(t, backend, `{"currency":"EUR"}`)
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
}
