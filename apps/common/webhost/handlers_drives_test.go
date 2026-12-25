package webhost

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/retnd/retnd/core/apicontract"
)

type drivesFakeBackend struct {
	*syncFakeBackend
	resp apicontract.DrivesResponse
	err  error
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
