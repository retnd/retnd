package webhost

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/service"
)

type drivesFakeBackend struct {
	*syncFakeBackend
	resp     apicontract.DrivesResponse
	err      error
	settings apicontract.DrivesSettings
	patched  *apicontract.UpdateDrivesSettingsRequest
}

func (f *drivesFakeBackend) DrivesSettings(context.Context) (apicontract.DrivesSettings, error) {
	return f.settings, f.err
}

func (f *drivesFakeBackend) UpdateDrivesSettings(_ context.Context, req apicontract.UpdateDrivesSettingsRequest) (apicontract.DrivesSettings, error) {
	f.patched = &req
	if f.err != nil {
		return apicontract.DrivesSettings{}, f.err
	}
	return f.settings, nil
}

func (f *drivesFakeBackend) Drives(context.Context) (apicontract.DrivesResponse, error) {
	return f.resp, f.err
}

func TestListDrives_ServesTheBackendsReadingUncached(t *testing.T) {
	years := 6.5
	backend := &drivesFakeBackend{syncFakeBackend: newSyncFakeBackend(), resp: apicontract.DrivesResponse{
		Enabled: true, Reader: "smartctl",
		Drives: []apicontract.Drive{{ID: "nvme0n1", Kind: "nvme", Health: "passed", YearsLeft: &apicontract.DriveYearsLeft{Mean: years, Basis: "weekly_writes"}}},
	}}
	rec := doGet(t, newTestRouterForStorage(t, backend), "/api/v1/drives")
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("%d %v %s", rec.Code, rec.Header(), rec.Body.String())
	}
	var got apicontract.DrivesResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Drives) != 1 || got.Drives[0].YearsLeft == nil || got.Drives[0].YearsLeft.Mean != years {
		t.Fatalf("%+v", got)
	}
}

func TestListDrives_ABackendThatFailsIsA500AndOneWithoutDrivesIsA503(t *testing.T) {
	failing := &drivesFakeBackend{syncFakeBackend: newSyncFakeBackend(), err: errors.New("journal closed")}
	if rec := doGet(t, newTestRouterForStorage(t, failing), "/api/v1/drives"); rec.Code != http.StatusInternalServerError {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if rec := doGet(t, newTestRouterForStorage(t, newSyncFakeBackend()), "/api/v1/drives"); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
}

func TestDrivesSettings_GetAndPatchGoThroughTheBackend(t *testing.T) {
	backend := &drivesFakeBackend{syncFakeBackend: newSyncFakeBackend(), settings: apicontract.DrivesSettings{Enabled: true, ReadEverySeconds: 86400, Devices: []apicontract.DriveDeviceSetting{{Path: "/dev/sda"}}}}
	router := newTestRouterForStorage(t, backend)
	rec := doGet(t, router, "/api/v1/settings/drives")
	var got apicontract.DrivesSettings
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK || got.Devices[0].Path != "/dev/sda" {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if rec := doGet(t, newTestRouterForStorage(t, newSyncFakeBackend()), "/api/v1/settings/drives"); rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("a backend without drive settings: %d", rec.Code)
	}
}

func TestDrivesSettings_AnInvalidPatchIsA400AndAFailureIsA500(t *testing.T) {
	for _, tc := range []struct {
		err  error
		want int
	}{
		{fmt.Errorf("%w: read_every is below an hour", service.ErrInvalidRequest), http.StatusBadRequest},
		{errors.New("disk full"), http.StatusInternalServerError},
	} {
		backend := &drivesFakeBackend{syncFakeBackend: newSyncFakeBackend(), err: tc.err}
		r := httptest.NewRequest(http.MethodPatch, "/api/v1/settings/drives", strings.NewReader(`{"enabled":true}`))
		r.Header.Set("Content-Type", "application/json")
		attachValidCSRF(r)
		rec := httptest.NewRecorder()
		newTestRouterForStorage(t, backend).ServeHTTP(rec, r)
		if rec.Code != tc.want || backend.patched == nil || backend.patched.Enabled == nil || !*backend.patched.Enabled {
			t.Fatalf("%v: %d %s", tc.err, rec.Code, rec.Body.String())
		}
	}
}
