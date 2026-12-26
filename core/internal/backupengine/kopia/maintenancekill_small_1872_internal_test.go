//go:build !kopiabench

package kopia

const (
	maintenanceKillFiles     = 2_000
	maintenanceKillFileBytes = 64 << 10
)
