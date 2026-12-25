package service

import (
	"context"
	"testing"

	"github.com/retnd/retnd/core/internal/config"
)

func TestDrives_WithoutADrivesBlockTheFeatureIsOffAndNothingIsRead(t *testing.T) {
	svc := newTestService(t, config.Source{Name: "src"})
	got, err := svc.Drives(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got.Enabled || len(got.Drives) != 0 || got.Drives == nil || got.Missing == nil {
		t.Fatalf("%+v", got)
	}
	if svc.DrivesMetrics(context.Background()) != "" {
		t.Fatal("an install without the block exposes no drive series")
	}
}
