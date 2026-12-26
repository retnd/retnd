package app

import (
	"context"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/state"
	"github.com/retnd/retnd/core/migrations"
)

func TestTheStateDirectoryIsTheOne081Wrote_1702(t *testing.T) {
	names, err := fs.Glob(migrations.FS, "*.sql")
	if err != nil {
		t.Fatalf("listing migrations: %v", err)
	}
	sort.Strings(names)
	unreleased := map[string]bool{"0024_local_content_checks.sql": true, "0025_drive_readings.sql": true, "0026_scrub_budget_ledger.sql": true, "0027_scrub_budget_changed_bytes.sql": true, "0028_snapshot_reads.sql": true, "0029_move_destination_claims.sql": true, "0030_retention_deletions.sql": true}
	last := names[len(names)-1]
	for i := len(names) - 1; i >= 0 && unreleased[last]; i-- {
		last = names[i]
	}
	if last != "0023_retired_artifacts.sql" {
		t.Fatalf("the newest migration that 0.8.1 could have shipped, once the unreleased ones are set aside, is %s; 0.8.1 shipped 0023_retired_artifacts.sql, so a journal this build opens is no longer the shape a 0.8.1 state directory has and the upgrade test below has to seed one at that version", last)
	}
}

type upgradeDeployment struct {
	svc      *Service
	tr       *fakeTransport
	journal  *state.Journal
	localDir string
	set      config.BackupSet
}

func configWrittenBy081(t *testing.T, dir, gate string) *config.Config {
	t.Helper()
	body := "poll_interval: 1h\n" +
		"state:\n" +
		"  database: " + filepath.Join(dir, "state.db") + "\n" +
		gate +
		"sources:\n" +
		"  - id: production\n" +
		"    backup_sets:\n" +
		"      - id: postgres-primary\n" +
		"        remote:\n" +
		"          type: local\n" +
		"        remote_path: " + filepath.Join(dir, "remote") + "\n" +
		"        local_path: " + filepath.Join(dir, "local") + "\n" +
		"        include:\n" +
		"          - \"*.dump\"\n" +
		"        completion:\n" +
		"          strategy: rename\n" +
		"        stale_after: 24h\n" +
		"retention:\n" +
		"  timezone: UTC\n" +
		"  week_starts_on: monday\n"
	path := filepath.Join(dir, "config-"+strconv.Itoa(len(gate))+".yaml")
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatalf("WriteFile: %v", err)
	}
	cfg, err := config.LoadAndValidate(path)
	if err != nil {
		t.Fatalf("this build refuses the configuration 0.8.1 ran on: %v", err)
	}
	return cfg
}

const gateAsOf081 = "incremental_engine:\n  enabled: false\n"

func deploymentAsOf081(t *testing.T) upgradeDeployment {
	t.Helper()
	dir := t.TempDir()
	cfg := configWrittenBy081(t, dir, gateAsOf081)
	tr := newFakeTransport()
	journal := openJournal(t)
	svc := New(cfg, journal, tr, nil)
	svc.Now = fixedNow(epoch)
	svc.Repositories = poisonEngine{t: t}
	return upgradeDeployment{svc: svc, tr: tr, journal: journal, localDir: filepath.Join(dir, "local"), set: cfg.Sources[0].BackupSets[0]}
}

func (d upgradeDeployment) cycle(t *testing.T, name string, at time.Time) {
	t.Helper()
	d.tr.put(name, "payload of "+name, at.Unix())
	d.svc.Now = fixedNow(at)
	for _, row := range d.svc.RunCycle(context.Background()).Sets {
		if row.Err != nil {
			t.Fatalf("the artifact set failed its cycle: %v", row.Err)
		}
	}
}

func (d upgradeDeployment) rows(t *testing.T) []string {
	t.Helper()
	records, err := d.journal.ListByBackupSet(context.Background(), d.set.ID)
	if err != nil {
		t.Fatalf("ListByBackupSet: %v", err)
	}
	out := make([]string, 0, len(records))
	for _, r := range records {
		out = append(out, fmt.Sprintf("local=%s remote=%s state=%s hash=%s/%s retries=%d error=%q discovered=%s",
			strings.TrimPrefix(r.LocalPath, d.localDir), r.RemotePath, r.State, r.LocalHashAlg, r.LocalHash,
			r.RetryCount, r.LastError, r.DiscoveredAt.UTC().Format(time.RFC3339)))
	}
	sort.Strings(out)
	return out
}

func TestUpgradingFrom081LeavesArtifactSetsWritingTheSameRowsAndOpensNoRepository_1702(t *testing.T) {
	t.Setenv(config.IncrementalEngineEnvVar, "")

	upgraded := deploymentAsOf081(t)
	stayed := deploymentAsOf081(t)
	for _, d := range []upgradeDeployment{upgraded, stayed} {
		d.cycle(t, "before-upgrade.dump", epoch)
	}

	upgraded.svc.Config = configWrittenBy081(t, filepath.Dir(upgraded.localDir), "")
	if !upgraded.svc.Config.IncrementalEngineEnabled() {
		t.Fatal("precondition: the 0.8.1 configuration, which has no incremental_engine block, does not resolve the gate on under this build")
	}
	for _, d := range []upgradeDeployment{upgraded, stayed} {
		d.cycle(t, "after-upgrade.dump", epoch.Add(time.Hour))
	}

	got, want := upgraded.rows(t), stayed.rows(t)
	if len(want) != 2 {
		t.Fatalf("the control deployment holds %d rows, want one per cycle: %v", len(want), want)
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("an artifact set wrote different journal rows after the gate resolved on\nupgraded:\n%s\nstayed on 0.8.1 behaviour:\n%s",
			strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}
