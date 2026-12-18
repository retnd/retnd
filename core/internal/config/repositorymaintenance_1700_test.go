package config

import (
	"reflect"
	"testing"
)

func TestRepositoryMaintenanceHasNoKnobButEnabled_1700(t *testing.T) {
	typ := reflect.TypeOf(RepositoryMaintenance{})
	var fields []string
	for i := 0; i < typ.NumField(); i++ {
		fields = append(fields, typ.Field(i).Name)
	}
	if !reflect.DeepEqual(fields, []string{"Enabled"}) {
		t.Errorf("repository_maintenance carries %v, want only Enabled: the cadence is the engine's own and the safety margins are not a parameter, so a field here is a way to shorten one (EPIC W section 7, ADR 0017)", fields)
	}
}

func TestRepositoryMaintenanceEnabledResolvesDomainThenDeploymentThenOn_1700(t *testing.T) {
	on, off := true, false
	for _, tc := range []struct {
		name           string
		global, domain *bool
		want           bool
	}{
		{name: "nobody says anything", want: true},
		{name: "the deployment turns it off", global: &off, want: false},
		{name: "the domain turns it off", domain: &off, want: false},
		{name: "the domain turns it back on", global: &off, domain: &on, want: true},
		{name: "the domain turns it off under a deployment that said on", global: &on, domain: &off, want: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &Config{RepositoryMaintenance: RepositoryMaintenance{Enabled: tc.global}}
			d := RepositoryDomainConfig{Maintenance: RepositoryMaintenance{Enabled: tc.domain}}
			if got := c.RepositoryMaintenanceEnabled(d); got != tc.want {
				t.Errorf("enabled = %v, want %v", got, tc.want)
			}
		})
	}
}
