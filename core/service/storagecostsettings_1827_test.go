package service

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/apicontract"
)

func TestStorageCostSettings_AFreshConfigShowsDefaultsAndTheProvidersToPickFrom_1827(t *testing.T) {
	svc, _ := openAssuranceService(t, "")
	got, err := svc.StorageCostSettings(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got.Currency != "USD" || got.PowerPricePerKwh != nil || got.HostSharePerMonth != nil || got.PriceFile != nil {
		t.Fatalf("defaults: %+v", got)
	}
	if len(got.Compare) != 3 || got.Compare[0] != "aws/standard/us-east-1" {
		t.Fatalf("compare: %v", got.Compare)
	}
	ids := map[string]bool{}
	for _, p := range got.AvailableProviders {
		if ids[p.ID] || p.Label == "" {
			t.Fatalf("a provider is listed twice or has no label: %+v", p)
		}
		ids[p.ID] = true
	}
	if !ids["backblaze/b2"] || !ids["cloudflare/r2"] {
		t.Fatalf("the shipped file's classes are offered: %d", len(ids))
	}
}

func TestStorageCostSettings_APatchWritesOnlyWhatWasSetAndClearsBackToTheDefault_1827(t *testing.T) {
	svc, path := openAssuranceService(t, "")
	ctx := context.Background()
	price, currency := 0.3, "eur"
	got, err := svc.UpdateStorageCostSettings(ctx, apicontractUpdate(&price, &currency, nil))
	if err != nil {
		t.Fatal(err)
	}
	if got.Currency != "EUR" || got.PowerPricePerKwh == nil || *got.PowerPricePerKwh != 0.3 {
		t.Fatalf("after the patch: %+v", got)
	}
	raw, _ := os.ReadFile(path)
	text := string(raw)
	if !strings.Contains(text, "power_price_per_kwh: 0.3") || !strings.Contains(text, "currency: EUR") {
		t.Fatalf("not persisted:\n%s", text)
	}
	if strings.Contains(text, "host_share_per_month") || strings.Contains(text, "compare") || strings.Contains(text, "price_file") {
		t.Fatalf("a key nobody set was written:\n%s", text)
	}
	negative, empty := -1.0, ""
	if _, err := svc.UpdateStorageCostSettings(ctx, apicontractUpdate(&negative, &empty, nil)); err != nil {
		t.Fatal(err)
	}
	raw, _ = os.ReadFile(path)
	if strings.Contains(string(raw), "storage_costs") {
		t.Fatalf("clearing the last key leaves the file as it was before:\n%s", raw)
	}
}

func TestStorageCostSettings_ARefusedPatchLeavesTheFileAlone_1827(t *testing.T) {
	svc, path := openAssuranceService(t, "")
	before, _ := os.ReadFile(path)
	bad := "dollars"
	if _, err := svc.UpdateStorageCostSettings(context.Background(), apicontractUpdate(nil, &bad, nil)); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("err = %v", err)
	}
	if _, err := svc.UpdateStorageCostSettings(context.Background(), apicontractUpdate(nil, nil, nil)); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("a patch that names nothing: %v", err)
	}
	dup := []string{"backblaze/b2", "backblaze/b2"}
	if _, err := svc.UpdateStorageCostSettings(context.Background(), apicontractUpdate(nil, nil, dup)); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("a provider listed twice: %v", err)
	}
	after, _ := os.ReadFile(path)
	if string(before) != string(after) {
		t.Fatal("a refused patch changed the file")
	}
}

func apicontractUpdate(power *float64, currency *string, compare []string) apicontract.UpdateStorageCostSettingsRequest {
	return apicontract.UpdateStorageCostSettingsRequest{PowerPricePerKwh: power, Currency: currency, Compare: compare}
}
