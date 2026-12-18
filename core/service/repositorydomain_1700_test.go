package service

import (
	"context"
	"testing"

	"github.com/retnd/retnd/core/internal/config"
)

func TestCreateRepositoryDomain1700_AnotherInstancesDomainIsDeclaredWithMaintenanceOff(t *testing.T) {
	for _, tc := range []struct {
		owner   string
		enabled bool
	}{
		{owner: "another-instance", enabled: false},
		{owner: "this", enabled: true},
		{owner: "", enabled: true},
	} {
		t.Run("owner "+tc.owner, func(t *testing.T) {
			svc := openRestoreTestService(t)
			req := validDomainRequest(t)
			req.MaintenanceOwner = tc.owner
			if _, err := svc.CreateRepositoryDomain(context.Background(), req); err != nil {
				t.Fatalf("CreateRepositoryDomain: %v", err)
			}

			cfg, err := config.Load(svc.configPath)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			var found *config.RepositoryDomainConfig
			for i := range cfg.RepositoryDomains {
				if cfg.RepositoryDomains[i].ID == req.ID {
					found = &cfg.RepositoryDomains[i]
				}
			}
			if found == nil {
				t.Fatalf("the declared domain %s is not in the written configuration", req.ID)
			}
			if got := cfg.RepositoryMaintenanceEnabled(*found); got != tc.enabled {
				t.Errorf("maintenance enabled = %v for maintenance_owner %q, want %v: a domain another instance maintains must never be claimed by this deployment's daemon", got, tc.owner, tc.enabled)
			}
			if tc.enabled && found.Maintenance.Enabled != nil {
				t.Errorf("a domain this deployment maintains was written with a maintenance key, which an older build cannot load")
			}
		})
	}
}
