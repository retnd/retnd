package service

import (
	"context"
	"fmt"
	"strings"

	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/config"
)

func (b *BackupService) refuseMovedRepositoryLocations(ctx context.Context, next *config.Config) error {
	inner := b.state.Load().inner
	running := inner.Config
	if running == nil {
		return nil
	}

	for _, was := range running.RepositoryDomains {
		for _, now := range next.RepositoryDomains {
			if now.ID != was.ID {
				continue
			}
			if was.Medium == "" && now.Medium == "" {
				break
			}
			if now.Domain.ID.IsZero() {
				now.Domain = was.Domain
			}

			from, ferr := inner.RepositoryPlaceIn(running, was)
			to, terr := inner.RepositoryPlaceIn(next, now)
			if ferr != nil || terr != nil {
				break
			}
			last, anchored := inner.LastConnectedPlace(was)
			if to == from || (anchored && to == last) {
				break
			}

			held, err := b.journal.DomainHasSnapshot(ctx, was.ID)
			if err != nil {
				return fmt.Errorf("service: asking whether repository domain %s holds snapshots: an internal error occurred", was.ID)
			}
			if !held {
				break
			}

			if anchored {
				return fmt.Errorf(
					"%w: repository domain %s holds snapshots, and this deployment last opened its repository in %s. This write would place it in %s, and a moved location looks exactly like an empty repository, so the next run would start a second history beside the first. Point the domain back at %s, or declare a new domain for %s",
					ErrInvalidRequest, was.ID, placeWords(last), placeWords(to), placeWords(last), placeWords(to))
			}

			return fmt.Errorf(
				"%w: repository domain %s holds snapshots, and this write would move it from %s, where the running configuration places it, to %s. This deployment has no record of where it last opened that repository, so it can't tell which of the two holds the snapshots. A moved location looks exactly like an empty repository and the next run would start a second history, so check which bucket holds the repository before moving it",
				ErrInvalidRequest, was.ID, placeWords(from), placeWords(to))
		}
	}

	return nil
}

func placeWords(p backupengine.StoragePlace) string {
	if p.Kind == backupengine.LocationS3 {
		return fmt.Sprintf("bucket %s under %s", p.Bucket, strings.TrimSuffix(p.Prefix, "/"))
	}

	return "this deployment's backup root"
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
