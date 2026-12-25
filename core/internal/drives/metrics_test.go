package drives

import (
	"strings"
	"testing"

	"github.com/retnd/retnd/core/apicontract"
)

func TestRenderMetricsIsEmptyWhenTheFeatureIsOff(t *testing.T) {
	if got := RenderMetrics(apicontract.DrivesResponse{}); got != "" {
		t.Fatalf("an install without a drives block exposes nothing: %q", got)
	}
}

func TestRenderMetricsOmitsWhatTheDriveDidNotReport(t *testing.T) {
	written := int64(1000)
	resp := apicontract.DrivesResponse{Enabled: true, Reader: "smartctl", Drives: []apicontract.Drive{
		{ID: "sda", Model: "A \"quoted\" model", Kind: "ssd", WrittenBytes: &written, Health: "unknown"},
	}}
	got := RenderMetrics(resp)
	for _, want := range []string{
		"# TYPE retnd_drive_info gauge",
		`retnd_drive_info{drive="sda",model="A \"quoted\" model",kind="ssd"} 1`,
		"# TYPE retnd_drive_written_bytes_total counter",
		`retnd_drive_written_bytes_total{drive="sda"} 1000`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
	for _, absent := range []string{"read_bytes_total", "wear_used", "health_passed", "years_left", "per_second", "temperature"} {
		if strings.Contains(got, absent) {
			t.Fatalf("%s would read as zero for a value nobody gave:\n%s", absent, got)
		}
	}
}

func TestRenderMetricsCarriesYearsHealthRatesAndWarnings(t *testing.T) {
	mean, sd, tb, retnd := 6.2, 1.1, 600.0, 5.0
	at := "2026-12-01T06:00:00Z"
	resp := apicontract.DrivesResponse{Enabled: true, Reader: "smartctl", ReadAt: &at, Drives: []apicontract.Drive{
		{ID: "nvme0n1", Kind: "nvme", Health: "failing", RatingTbw: &tb,
			YearsLeft: &apicontract.DriveYearsLeft{Mean: mean, Sd: &sd, Basis: "weekly_writes"},
			Rates:     &apicontract.DriveRates{ReadBps: 100, WriteBps: 50, RetndReadBps: &retnd},
			Warnings:  []apicontract.DriveWarning{{Code: "health_failing"}}},
	}}
	got := RenderMetrics(resp)
	for _, want := range []string{
		`retnd_drive_health_passed{drive="nvme0n1"} 0`,
		`retnd_drive_years_left{drive="nvme0n1",basis="weekly_writes"} 6.2`,
		`retnd_drive_years_left_deviation{drive="nvme0n1"} 1.1`,
		`retnd_drive_rated_written_bytes{drive="nvme0n1"} 6e+14`,
		`retnd_drive_read_bytes_per_second{drive="nvme0n1"} 100`,
		`retnd_drive_retnd_read_bytes_per_second{drive="nvme0n1"} 5`,
		`retnd_drive_warning{drive="nvme0n1",code="health_failing"} 1`,
		`retnd_drive_last_read_timestamp_seconds{reader="smartctl"} 1.7961048e+09`,
	} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
}
