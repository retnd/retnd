package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/state"
)

func cleanMachineFor(t *testing.T, dying *config.Config, bs config.BackupSet) (*config.Config, config.BackupSet) {
	t.Helper()

	sourceDir := t.TempDir()
	if err := os.WriteFile(filepath.Join(sourceDir, "after.txt"), []byte("written on the rebuilt machine\n"), 0o600); err != nil {
		t.Fatalf("seeding the rebuilt machine's source: %v", err)
	}

	clean := bs
	clean.UUID = "2b7e1c94-5d3a-4f60-8e21-9c4b7a0d6e13"
	clean.RemotePath = sourceDir

	identity, err := model.NewSourceIdentity(model.SourceIdentityInput{
		SetUUID:  clean.UUID,
		Endpoint: model.SourceEndpoint{Kind: "local"},
		Root:     model.SourceRoot{Path: sourceDir, MountPrefix: sourceDir},
	})
	if err != nil {
		t.Fatalf("NewSourceIdentity: %v", err)
	}

	clean.SourceIdentity = identity

	cfg := testConfig(t, testSource("production", clean))
	cfg.Capacity.BackupRoot = dying.Capacity.BackupRoot
	cfg.RepositoryDomains = dying.RepositoryDomains

	return cfg, clean
}

func TestRunCycle_ACleanMachineAdoptsTheRestorePointsTheRepositoryHoldsForItsSet_1707(t *testing.T) {
	t.Parallel()

	cfg, bs, sourceDir := incrementalDeployment(t)
	svc, _ := incrementalService(t, cfg)
	ctx := context.Background()

	for i, body := range [][]byte{incompressibleBytes(64<<10, 1707), incompressibleBytes(64<<10, 1708)} {
		seedTree(t, sourceDir, map[string][]byte{"index.txt": body})

		set := svc.RunCycle(ctx).Sets[0]
		if set.Err != nil || set.Snapshot == nil || !set.Snapshot.Succeeded() {
			t.Fatalf("run %d on the machine that dies did not reach a restore point: %v %+v", i, set.Err, set.Snapshot)
		}
	}

	repo := openTestRepository(t, cfg, bs)

	written, err := repo.ListSnapshots(ctx, snapshotSource(bs))
	if err != nil {
		t.Fatalf("ListSnapshots: %v", err)
	}

	if len(written) != 2 {
		t.Fatalf("the repository holds %d snapshots after two runs, want 2", len(written))
	}

	for _, info := range written {
		t.Logf("manifest %s carries tags %v", info.ID, info.Tags)

		if info.Tags[backupengine.TagKeyBackupSet] != bs.ID.String() || info.Tags[backupengine.TagKeyDomain] != bs.Repository.Domain.String() {
			t.Errorf("manifest %s does not carry the set and domain tags adoption matches on: %v", info.ID, info.Tags)
		}

		for key, value := range info.Tags {
			if strings.Contains(strings.ToLower(key+value), strings.ToLower(bs.UUID)) {
				t.Errorf("manifest %s carries the set's uuid in %s=%s, so the uuid could be matched on after all", info.ID, key, value)
			}
		}
	}

	cleanCfg, cleanSet := cleanMachineFor(t, cfg, bs)
	cleanSvc, cleanJournal := incrementalService(t, cleanCfg)

	set := cleanSvc.RunCycle(ctx).Sets[0]
	if set.Err != nil {
		t.Fatalf("the rebuilt machine's first pass failed: %v", set.Err)
	}

	rows, err := cleanJournal.ListSnapshotRuns(ctx, snapshotLineage(cleanSet), 50)
	if err != nil {
		t.Fatalf("listing the rebuilt machine's runs: %v", err)
	}

	bySnapshot := make(map[string]state.SnapshotRun, len(rows))
	for _, row := range rows {
		bySnapshot[row.SnapshotID] = row
	}

	for _, info := range written {
		row, ok := bySnapshot[string(info.ID)]
		if !ok {
			t.Errorf("the rebuilt machine's catalog has no row for manifest %s that the repository holds for %s", info.ID, bs.ID)

			continue
		}

		if row.Phase != state.PhaseSuccess || row.VerificationStatus != state.SnapshotVerificationPassed {
			t.Errorf("the adopted manifest %s is at %s with verification %q, want a verified restore point", info.ID, row.Phase, row.VerificationStatus)
		}

		if row.SetUUID != snapshotLineage(cleanSet) {
			t.Errorf("the adopted manifest %s was recorded under lineage %s, want the declared set's %s", info.ID, row.SetUUID, snapshotLineage(cleanSet))
		}
	}

	if set.Snapshot == nil || !set.Snapshot.Succeeded() {
		t.Fatalf("the rebuilt machine's own run did not succeed: %+v", set.Snapshot)
	}

	lkg, err := cleanJournal.LastKnownGoodSnapshot(ctx, snapshotLineage(cleanSet))
	if err != nil {
		t.Fatalf("LastKnownGoodSnapshot: %v", err)
	}

	if lkg.RunID != set.Snapshot.Run.RunID {
		t.Errorf("last known good is %s, want the rebuilt machine's own newer run %s: adopting older points must not take it", lkg.RunID, set.Snapshot.Run.RunID)
	}
}
