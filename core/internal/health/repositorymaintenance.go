package health

import "time"

type RepositoryMaintenanceHealth struct {
	Domain         string
	Scheduled      bool
	Overdue        bool
	LastFull       time.Time
	ReclaimedBytes int64
}
