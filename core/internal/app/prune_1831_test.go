package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/localread"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/retention"
	"github.com/retnd/retnd/core/internal/state"
	"github.com/retnd/retnd/core/internal/transport"
)

type unreadableFS struct {
	pathCountingFS
	unreadable string
}

func (u *unreadableFS) Open(path string) (localread.File, error) {
	if filepath.Base(path) == u.unreadable {
		return nil, errors.New("input/output error")
	}
	return u.pathCountingFS.Open(path)
}

type pruneRig1831 struct {
	svc     *Service
	journal *state.Journal
	sets    []config.BackupSet
	newest  map[model.BackupSetID]state.Record
	counted *pathCountingFS
}

func newPruneRig1831(t *testing.T, priority string, setNames ...string) *pruneRig1831 {
	t.Helper()
	ctx := context.Background()
	source := transport.Source{ID: "prune-test"}
	tr := newFakeTransport()
	journal := openJournal(t)
	oldDay := time.Date(2026, 8, 1, 12, 0, 0, 0, time.UTC)
	newDay := time.Date(2026, 8, 28, 12, 0, 0, 0, time.UTC)
	var sets []config.BackupSet
	for _, name := range setNames {
		bs := testBackupSet(t, t.TempDir())
		bs.Name, bs.ID = name, mustSetID(t, "production", name)
		sets = append(sets, bs)
	}
	oldRecs := map[model.BackupSetID]state.Record{}
	newRecs := map[model.BackupSetID]state.Record{}
	tr.put("old.dump", "old payload", oldDay.Unix())
	for _, bs := range sets {
		oldRecs[bs.ID] = discoverAt(t, ctx, journal, tr, source, bs, oldDay)
	}
	tr.put("new.dump", "new payload", newDay.Unix())
	for _, bs := range sets {
		newRecs[bs.ID] = discoverAt(t, ctx, journal, tr, source, bs, newDay)
	}
	cfg := testConfig(t, testSource("production", sets...))
	cfg.Retention = pruneDailyOnlyRetention()
	resolveTestRetention(cfg)
	if priority != "" {
		cfg.AssuranceBlock = &config.AssuranceBlock{Priority: priority}
	}
	if err := cfg.ResolveAssurance(); err != nil {
		t.Fatal(err)
	}
	svc := New(cfg, journal, tr, nil)
	for _, bs := range sets {
		tr.put("old.dump", "old payload", oldDay.Unix())
		tr.put("new.dump", "new payload", newDay.Unix())
		svc.Now = fixedNow(oldDay)
		svc.processArtifact(ctx, source, bs, oldRecs[bs.ID])
		svc.Now = fixedNow(newDay)
		svc.processArtifact(ctx, source, bs, newRecs[bs.ID])
	}
	svc.ReconcileAll(ctx)
	counted := &pathCountingFS{bytes: map[string]int64{}}
	svc.Reads = localread.New(localread.Options{FS: counted})
	return &pruneRig1831{svc: svc, journal: journal, sets: sets, newest: newRecs, counted: counted}
}

func (r *pruneRig1831) overwriteNewest(t *testing.T, bs config.BackupSet) {
	t.Helper()
	path := filepath.Join(bs.LocalPath, "new.dump")
	if err := os.WriteFile(path, []byte("rotten byte"), 0o600); err != nil {
		t.Fatal(err)
	}
}

func (r *pruneRig1831) stateOfNewest(t *testing.T, bs config.BackupSet) string {
	t.Helper()
	rec, err := r.journal.Get(context.Background(), r.newest[bs.ID].Artifact)
	if err != nil {
		t.Fatal(err)
	}
	return rec.State
}

func requireFile1831(t *testing.T, bs config.BackupSet, name string, want bool) {
	t.Helper()
	_, err := os.Stat(filepath.Join(bs.LocalPath, name))
	if want && err != nil {
		t.Errorf("%s in %s should still be there: %v", name, bs.Name, err)
	}
	if !want && err == nil {
		t.Errorf("%s in %s should have been deleted", name, bs.Name)
	}
}

func TestIssue1831_PruneKeepsTheOlderCopyWhenTheNewestWasOverwrittenAtTheSameSize(t *testing.T) {
	rig := newPruneRig1831(t, "", "alpha")
	bs := rig.sets[0]
	rig.overwriteNewest(t, bs)
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(bs.LocalPath, "new.dump"), later, later); err != nil {
		t.Fatal(err)
	}
	rig.svc.ReconcileAll(context.Background())
	if got := rig.stateOfNewest(t, bs); got != "COMPLETE" {
		t.Fatalf("reconcile alone should only mark the copy changed, state is %s", got)
	}

	plan, err := rig.svc.PruneApply(context.Background(), bs.ID)
	if err != nil {
		t.Fatal(err)
	}
	requireFile1831(t, bs, "old.dump", true)
	if got := rig.stateOfNewest(t, bs); got != "QUARANTINED_LOST" {
		t.Errorf("the overwritten newest copy is %s, want QUARANTINED_LOST", got)
	}
	for _, v := range plan.Verdicts {
		if v.Artifact.Name == "old.dump" && v.Action == retention.PruneDelete {
			t.Errorf("old.dump was deleted on the strength of an overwritten restore point: %+v", v)
		}
	}
	if got := rig.svc.Reads.Totals()[localread.OpDeleteGate]; got == 0 {
		t.Errorf("the restore point was not read as a delete_gate read: %v", rig.svc.Reads.Totals())
	}
}

func TestIssue1831_PruneKeepsTheOlderCopyWhenTheNewestRottedWithoutAnyMetadataChange(t *testing.T) {
	rig := newPruneRig1831(t, "", "alpha")
	bs := rig.sets[0]
	path := filepath.Join(bs.LocalPath, "new.dump")
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	rig.overwriteNewest(t, bs)
	if err := os.Chtimes(path, before.ModTime(), before.ModTime()); err != nil {
		t.Fatal(err)
	}

	if _, err := rig.svc.PruneApply(context.Background(), bs.ID); err != nil {
		t.Fatal(err)
	}
	requireFile1831(t, bs, "old.dump", true)
	if got := rig.stateOfNewest(t, bs); got != "QUARANTINED_LOST" {
		t.Errorf("the rotted newest copy is %s, want QUARANTINED_LOST", got)
	}
}

func TestIssue1831_PruneDeletesNothingWhenTheNewestCannotBeRead(t *testing.T) {
	rig := newPruneRig1831(t, "", "alpha")
	bs := rig.sets[0]
	rig.svc.Reads = localread.New(localread.Options{FS: &unreadableFS{
		pathCountingFS: pathCountingFS{bytes: map[string]int64{}}, unreadable: "new.dump",
	}})

	plan, err := rig.svc.PruneApply(context.Background(), bs.ID)
	if err != nil {
		t.Fatal(err)
	}
	requireFile1831(t, bs, "old.dump", true)
	requireFile1831(t, bs, "new.dump", true)
	if got := rig.stateOfNewest(t, bs); got != "COMPLETE" {
		t.Errorf("an unreadable copy is %s, it must be left alone and not quarantined", got)
	}
	var held bool
	for _, v := range plan.Verdicts {
		if v.Artifact.Name == "old.dump" {
			held = v.Action == retention.PruneRefuse && strings.Contains(v.Reason, "new.dump") && strings.Contains(v.Reason, "input/output error")
		}
	}
	if !held {
		t.Errorf("the plan does not say why old.dump is held: %+v", plan.Verdicts)
	}
}

func TestIssue1831_PruneReadsTheRestorePointOfEverySetAndHoldsOnlyTheBadOne(t *testing.T) {
	rig := newPruneRig1831(t, "", "alpha", "beta")
	alpha, beta := rig.sets[0], rig.sets[1]
	rig.overwriteNewest(t, alpha)

	for _, bs := range rig.sets {
		if _, err := rig.svc.PruneApply(context.Background(), bs.ID); err != nil {
			t.Fatal(err)
		}
	}
	requireFile1831(t, alpha, "old.dump", true)
	requireFile1831(t, beta, "old.dump", false)
	requireFile1831(t, beta, "new.dump", true)
	if got := rig.svc.Reads.Totals()[localread.OpDeleteGate]; got != 22 {
		t.Errorf("read %d bytes for the delete gate, want one read of each set's 11 byte restore point", got)
	}
}

func TestIssue1831_PruneUnderIntegrityPriorityKeepsTheOlderCopyOfAnOverwrittenNewest(t *testing.T) {
	rig := newPruneRig1831(t, config.PriorityIntegrity, "alpha")
	bs := rig.sets[0]
	rig.overwriteNewest(t, bs)
	rig.svc.ReconcileAll(context.Background())

	if _, err := rig.svc.PruneApply(context.Background(), bs.ID); err != nil {
		t.Fatal(err)
	}
	requireFile1831(t, bs, "old.dump", true)
	if got := rig.stateOfNewest(t, bs); got != "QUARANTINED_LOST" {
		t.Errorf("the overwritten newest copy is %s, want QUARANTINED_LOST", got)
	}
}

func TestIssue1831_PruneStillDeletesAfterOneReadOfAGoodNewest(t *testing.T) {
	rig := newPruneRig1831(t, "", "alpha")
	bs := rig.sets[0]

	if _, err := rig.svc.PruneApply(context.Background(), bs.ID); err != nil {
		t.Fatal(err)
	}
	requireFile1831(t, bs, "old.dump", false)
	requireFile1831(t, bs, "new.dump", true)
	if got := rig.svc.Reads.Totals()[localread.OpDeleteGate]; got != 11 {
		t.Errorf("read %d bytes for the delete gate, want one read of the 11 byte restore point", got)
	}
	if got := rig.counted.read(filepath.Join(bs.LocalPath, "new.dump")); got != 11 {
		t.Errorf("the restore point was read %d bytes, want 11", got)
	}
}

func TestIssue1831_PrunePreviewSaysTheRestorePointWillBeReadAndReadsNothing(t *testing.T) {
	rig := newPruneRig1831(t, "", "alpha")
	bs := rig.sets[0]

	plan, err := rig.svc.PrunePreview(context.Background(), bs.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(plan.RestorePointRead, "new.dump") || !strings.Contains(plan.RestorePointRead, "read") {
		t.Errorf("the preview does not announce the read: %q", plan.RestorePointRead)
	}
	if got := rig.svc.Reads.Totals()[localread.OpDeleteGate]; got != 0 {
		t.Errorf("a preview read %d bytes", got)
	}
	requireFile1831(t, bs, "old.dump", true)
}
