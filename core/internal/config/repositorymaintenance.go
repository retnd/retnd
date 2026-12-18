package config

type RepositoryMaintenance struct {
	Enabled *bool `yaml:"enabled,omitempty"`
}

func (c *Config) RepositoryMaintenanceEnabled(domain RepositoryDomainConfig) bool {
	if domain.Maintenance.Enabled != nil {
		return *domain.Maintenance.Enabled
	}
	if c.RepositoryMaintenance.Enabled != nil {
		return *c.RepositoryMaintenance.Enabled
	}
	return true
}
