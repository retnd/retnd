package metrics_test

import (
	"strings"
	"testing"

	"github.com/retnd/retnd/core/internal/health"
	"github.com/retnd/retnd/core/internal/metrics"
)

func TestScrub_BudgetGaugesRenderOnlyWhenThereIsABudget(t *testing.T) {
	none := metrics.Render(health.Report{})
	if strings.Contains(none, "retnd_scrub_budget") {
		t.Errorf("a deployment with no budget renders budget gauges:\n%s", none)
	}
	text := metrics.Render(health.Report{ScrubBudget: &health.ScrubBudgetHealth{RemainingBytes: 1234, CoversCadence: false}})
	for _, want := range []string{
		"# TYPE retnd_scrub_budget_remaining_bytes gauge",
		"retnd_scrub_budget_remaining_bytes 1234\n",
		"# TYPE retnd_scrub_budget_covers_cadence gauge",
		"retnd_scrub_budget_covers_cadence 0\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("exposition lacks %q", want)
		}
	}
}
