package service

import (
	"context"
	"fmt"
	"strings"

	"github.com/retnd/retnd/core/internal/config"
)

func (b *BackupService) refuseMovedRepositoryLocations(ctx context.Context, next *config.Config) error {
	running := b.state.Load().inner.Config
	if running == nil {
		return nil
	}

	for _, was := range running.RepositoryDomains {
		for _, now := range next.RepositoryDomains {
			if now.ID != was.ID {
				continue
			}

			fromKey, from := repositoryPlace(running, was)
			toKey, to := repositoryPlace(next, now)
			if fromKey == toKey {
				break
			}

			held, err := b.journal.DomainHasSnapshot(ctx, was.ID)
			if err != nil {
				return fmt.Errorf("service: asking whether repository domain %s holds snapshots: an internal error occurred", was.ID)
			}
			if held {
				return fmt.Errorf(
					"%w: repository domain %s holds snapshots in %s, and its location is fixed once it holds one. A moved location looks exactly like an empty repository, so the next run would start a second history beside the first. Keep it in %s, or declare a new domain for %s",
					ErrInvalidRequest, was.ID, from, from, to)
			}

			break
		}
	}

	return nil
}

func repositoryPlace(cfg *config.Config, d config.RepositoryDomainConfig) (string, string) {
	if d.Medium == "" {
		return "", "this deployment's backup root"
	}

	for _, m := range cfg.StorageMediums {
		if m.ID == d.Medium {
			return strings.Join([]string{m.Endpoint, m.Region, m.Bucket, strings.Trim(m.Prefix, "/")}, "\x00"),
				fmt.Sprintf("bucket %s of storage medium %s", m.Bucket, m.ID)
		}
	}

	return "undeclared " + d.Medium, "storage medium " + d.Medium
}

func bucketMaintenanceRequests(cfg *config.Config, domain string) string {
	if cfg == nil {
		return ""
	}

	for _, d := range cfg.RepositoryDomains {
		if d.ID != domain || d.Medium == "" {
			continue
		}

		for _, m := range cfg.StorageMediums {
			if m.ID == d.Medium {
				return fmt.Sprintf(
					"this repository is in bucket %s of storage medium %s. A full pass lists every object under the repository's prefix, and a bucket is billed per request, so every full pass pays for a listing of the whole repository. A quick pass skips that listing and measures nothing (ADR 0017)",
					m.Bucket, m.ID)
			}
		}
	}

	return ""
}
