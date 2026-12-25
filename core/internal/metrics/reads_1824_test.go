package metrics

import (
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/health"
)

func TestMetrics_BytesReadTotalByOp(t *testing.T) {
	rate := int64(40 << 20)
	report := health.Report{
		GeneratedAt: time.Unix(1700000000, 0).UTC(),
		Reads: health.ReadsHealth{
			BytesRead: map[string]int64{"reconcile": 678, "scrub": 40, "delete_gate": 0},
			RateLimit: &rate,
		},
	}

	out := Render(report)

	for _, want := range []string{
		"# TYPE retnd_bytes_read_total counter",
		"retnd_bytes_read_total{op=\"reconcile\"} 678",
		"retnd_bytes_read_total{op=\"scrub\"} 40",
		"retnd_bytes_read_total{op=\"delete_gate\"} 0",
		"retnd_read_rate_limit_bytes_per_second 41943040",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}

func TestMetrics_CoverageGaugesAbsentWithoutAReading(t *testing.T) {
	out := Render(health.Report{GeneratedAt: time.Unix(1700000000, 0).UTC()})

	for _, name := range []string{"retnd_scrub_coverage_age_seconds{", "retnd_last_full_coverage_timestamp_seconds "} {
		if strings.Contains(out, "\n"+name) {
			t.Errorf("%s has a sample although nothing was measured", name)
		}
	}
}

func TestMetrics_CoverageGaugesRenderTheReading(t *testing.T) {
	set := mustSet("src", "docs")
	age := 36 * time.Hour
	last := time.Unix(1699990000, 0).UTC()
	report := health.Report{
		GeneratedAt: time.Unix(1700000000, 0).UTC(),
		BackupSets:  []health.BackupSetHealth{{Set: set, ScrubCoverageAge: &age}},
		Reads:       health.ReadsHealth{LastFullCoverage: &last},
	}

	out := Render(report)

	for _, want := range []string{
		"retnd_scrub_coverage_age_seconds{backup_set=\"src/docs\"} 129600",
		"retnd_last_full_coverage_timestamp_seconds 1699990000",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in:\n%s", want, out)
		}
	}
}
