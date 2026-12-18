package metrics

import (
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/health"
)

func TestRepositoryMaintenanceFamiliesPerDomain_1700(t *testing.T) {
	full := time.Date(2026, 12, 17, 3, 0, 0, 0, time.UTC)
	out := Render(health.Report{RepositoryMaintenance: []health.RepositoryMaintenanceHealth{
		{Domain: "production-vault", Scheduled: true, LastFull: full, ReclaimedBytes: 4096},
		{Domain: "offsite", Overdue: true},
	}})

	for _, want := range []string{
		`retnd_repository_maintenance_overdue{repository_domain="production-vault"} 0`,
		`retnd_repository_maintenance_overdue{repository_domain="offsite"} 1`,
		`retnd_repository_maintenance_scheduled{repository_domain="production-vault"} 1`,
		`retnd_repository_maintenance_scheduled{repository_domain="offsite"} 0`,
		`retnd_repository_maintenance_last_full_timestamp_seconds{repository_domain="production-vault"} 1797476400`,
		`retnd_repository_maintenance_reclaimed_bytes{repository_domain="production-vault"} 4096`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("the scrape is missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, `retnd_repository_maintenance_last_full_timestamp_seconds{repository_domain="offsite"}`) {
		t.Errorf("a domain that never had a full window rendered a last-full timestamp, which reads as the epoch")
	}
}

func TestADeploymentWithNoRepositoryDomainScrapesNoMaintenanceFamily_1700(t *testing.T) {
	if out := Render(health.Report{}); strings.Contains(out, "repository_maintenance") {
		t.Errorf("a deployment that declares no repository domain rendered a maintenance family:\n%s", out)
	}
}
