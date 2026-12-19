package snapshotlifecycle_test

import (
	"context"
	"errors"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/snapshotlifecycle"
	"github.com/retnd/retnd/core/internal/state"
)

var deadMachineSource = backupengine.Source{Host: "nas", User: "retnd", Path: "/the-machine-that-died"}

type wholeRepository struct {
	*fakeRepository
}

func (w wholeRepository) ListRepositorySnapshots(_ context.Context, tags map[string]string) ([]backupengine.SnapshotInfo, error) {
	if w.listErr != nil {
		return nil, w.listErr
	}

	out := make([]backupengine.SnapshotInfo, 0, len(w.snapshots))

	for _, info := range w.snapshots {
		if carriesTags(info, tags) {
			out = append(out, info)
		}
	}

	sort.Slice(out, func(i, j int) bool { return out[i].Start.Before(out[j].Start) })

	return out, nil
}

func carriesTags(info backupengine.SnapshotInfo, tags map[string]string) bool {
	for k, v := range tags {
		if info.Tags[k] != v {
			return false
		}
	}

	return true
}

type askingRepository struct {
	*fakeRepository

	asked []map[string]string
}

func (a *askingRepository) ListRepositorySnapshots(ctx context.Context, tags map[string]string) ([]backupengine.SnapshotInfo, error) {
	a.asked = append(a.asked, tags)

	return wholeRepository{a.fakeRepository}.ListRepositorySnapshots(ctx, tags)
}

func repositoryPoint(id string, set model.BackupSetID, domain string, start time.Time) backupengine.SnapshotInfo {
	return backupengine.SnapshotInfo{
		ID:     backupengine.SnapshotID(id),
		Source: deadMachineSource,
		Start:  start,
		End:    start.Add(time.Minute),
		Files:  2,
		Bytes:  20,
		Tags: map[string]string{
			backupengine.TagKeyBackupSet:      set.String(),
			backupengine.TagKeyDomain:         domain,
			backupengine.TagKeyRun:            "run-on-the-dead-machine-" + id,
			backupengine.TagKeySourceComplete: "true",
		},
	}
}

func adoptionRequest(set model.BackupSetID, repo snapshotlifecycle.Repository) snapshotlifecycle.ReconcileRequest {
	req := reconcileRequest(set, repo)
	req.VerificationLevel = model.LevelStructural

	return req
}

func rowFor(t *testing.T, j *state.Journal, set model.BackupSetID, snapshotID string) (state.SnapshotRun, bool) {
	t.Helper()

	rows, err := j.ListSnapshotRuns(context.Background(), setUUID(set), 50)
	if err != nil {
		t.Fatalf("listing runs: %v", err)
	}

	for _, row := range rows {
		if row.SnapshotID == snapshotID {
			return row, true
		}
	}

	return state.SnapshotRun{}, false
}

func TestReconcile_PointsTaggedForThisSetUnderAnotherSourceAreAdoptedThenVerified_1707(t *testing.T) {
	t.Parallel()

	j := journal(t)
	set := setID(t, "docs")

	fake := newFakeRepository()
	older := time.Date(2026, 9, 1, 3, 0, 0, 0, time.UTC)
	fake.snapshots["snap-older"] = repositoryPoint("snap-older", set, testDomain, older)
	fake.snapshots["snap-newer"] = repositoryPoint("snap-newer", set, testDomain, older.Add(24*time.Hour))
	repo := wholeRepository{fake}

	r := reconciler(t, j)

	rep, err := r.Reconcile(context.Background(), adoptionRequest(set, repo))
	if err != nil {
		t.Fatalf("reconciling: %v", err)
	}

	for _, id := range []string{"snap-older", "snap-newer"} {
		row, ok := rowFor(t, j, set, id)
		if !ok {
			t.Fatalf("no row of this set's lineage records %s, which the repository holds under this set's tags", id)
		}

		if row.Phase != state.PhaseSuccess || row.VerificationStatus != state.SnapshotVerificationPassed {
			t.Errorf("%s is at %s with verification %q, want a verified restore point", id, row.Phase, row.VerificationStatus)
		}

		if row.Domain != testDomain {
			t.Errorf("%s was recorded in domain %q, want %q", id, row.Domain, testDomain)
		}
	}

	if rep.LastKnownGoodRunID == "" {
		t.Fatal("after adopting two verified points the set has no restore point")
	}

	if newest, _ := rowFor(t, j, set, "snap-newer"); rep.LastKnownGoodRunID != newest.RunID {
		t.Errorf("last known good is %s, want the newest adopted point %s", rep.LastKnownGoodRunID, newest.RunID)
	}

	if fake.verifyCalls != 2 {
		t.Errorf("the pass verified %d times, want once per adopted point", fake.verifyCalls)
	}

	if fake.treeCalls != 0 || len(fake.snapshots) != 2 {
		t.Errorf("adoption wrote to the repository: %d snapshots taken, %d held", fake.treeCalls, len(fake.snapshots))
	}

	verdictOf(t, rep, snapshotlifecycle.VerdictManifestAdopted)

	second, err := r.Reconcile(context.Background(), adoptionRequest(set, repo))
	if err != nil {
		t.Fatalf("second pass: %v", err)
	}

	if changed := second.Changed(); len(changed) != 0 {
		t.Errorf("a second pass over the same repository changed %d rows: %+v", len(changed), changed)
	}

	if fake.verifyCalls != 2 {
		t.Errorf("a second pass verified again, %d calls in total", fake.verifyCalls)
	}
}

func TestReconcile_AnAdoptedPointIsNoRestorePointUntilItsVerificationPasses_1707(t *testing.T) {
	t.Parallel()

	j := journal(t)
	set := setID(t, "docs")

	fake := newFakeRepository()
	fake.verifyErr = errors.New("a pack blob is missing")
	fake.snapshots["snap-damaged"] = repositoryPoint("snap-damaged", set, testDomain, time.Date(2026, 9, 1, 3, 0, 0, 0, time.UTC))

	if _, err := reconciler(t, j).Reconcile(context.Background(), adoptionRequest(set, wholeRepository{fake})); err != nil {
		t.Fatalf("reconciling: %v", err)
	}

	row, ok := rowFor(t, j, set, "snap-damaged")
	if !ok {
		t.Fatal("the damaged point was not recorded at all, so nothing tells the operator it is there")
	}

	if row.Phase == state.PhaseSuccess || row.LastKnownGood {
		t.Errorf("a point whose verification failed is at %s with last known good %v", row.Phase, row.LastKnownGood)
	}

	if row.VerificationStatus != state.SnapshotVerificationFailed {
		t.Errorf("verification status %q, want failed", row.VerificationStatus)
	}

	if _, err := j.LastKnownGoodSnapshot(context.Background(), setUUID(set)); !errors.Is(err, state.ErrSnapshotRunNotFound) {
		t.Errorf("the set advertises a restore point after its only adopted point failed verification: %v", err)
	}

	if _, ok := fake.snapshots["snap-damaged"]; !ok {
		t.Error("the damaged manifest was deleted")
	}
}

func TestReconcile_APointWhoseDomainTagDisagreesIsReportedAndNotAdopted_1707(t *testing.T) {
	t.Parallel()

	j := journal(t)
	set := setID(t, "docs")

	fake := newFakeRepository()
	fake.snapshots["snap-elsewhere"] = repositoryPoint("snap-elsewhere", set, "offsite", time.Date(2026, 9, 1, 3, 0, 0, 0, time.UTC))

	rep, err := reconciler(t, j).Reconcile(context.Background(), adoptionRequest(set, wholeRepository{fake}))
	if err != nil {
		t.Fatalf("reconciling: %v", err)
	}

	if fake.verifyCalls != 0 {
		t.Errorf("a point written for another domain was verified %d times, as though it were being adopted", fake.verifyCalls)
	}

	row, ok := rowFor(t, j, set, "snap-elsewhere")
	if !ok {
		t.Fatal("a point whose domain tag disagrees with its repository was not reported")
	}

	if row.Phase != state.PhaseQuarantined {
		t.Errorf("the disagreeing point is at %s, want %s", row.Phase, state.PhaseQuarantined)
	}

	if !strings.Contains(row.Reason, "offsite") {
		t.Errorf("the report does not name the domain the point claims: %q", row.Reason)
	}

	if rep.LastKnownGoodRunID != "" {
		t.Errorf("the disagreeing point became the restore point %s", rep.LastKnownGoodRunID)
	}
}

func TestReconcile_PointsOfAnotherSetOrIncompleteOnesAreNotAdopted_1707(t *testing.T) {
	t.Parallel()

	j := journal(t)
	set := setID(t, "docs")
	other := setID(t, "photos")

	fake := newFakeRepository()
	at := time.Date(2026, 9, 1, 3, 0, 0, 0, time.UTC)
	fake.snapshots["snap-photos"] = repositoryPoint("snap-photos", other, testDomain, at)
	incomplete := repositoryPoint("snap-cut-short", set, testDomain, at.Add(time.Hour))
	incomplete.Incomplete = "the upload was cancelled"
	fake.snapshots["snap-cut-short"] = incomplete

	if _, err := reconciler(t, j).Reconcile(context.Background(), adoptionRequest(set, wholeRepository{fake})); err != nil {
		t.Fatalf("reconciling: %v", err)
	}

	for _, id := range []string{"snap-photos", "snap-cut-short"} {
		if row, ok := rowFor(t, j, set, id); ok && row.Phase == state.PhaseSuccess {
			t.Errorf("%s became a restore point of %s", id, set)
		}
	}

	if fake.verifyCalls != 0 {
		t.Errorf("%d verifications ran for points this set must not adopt", fake.verifyCalls)
	}
}

func TestReconcile_AnOlderPointFoundLaterLeavesTheNewerAdoptedRestorePointWhereItIs_1707(t *testing.T) {
	t.Parallel()

	j := journal(t)
	set := setID(t, "docs")

	fake := newFakeRepository()
	newer := time.Date(2026, 9, 2, 3, 0, 0, 0, time.UTC)
	fake.snapshots["snap-newer"] = repositoryPoint("snap-newer", set, testDomain, newer)

	r := reconciler(t, j)

	first, err := r.Reconcile(context.Background(), adoptionRequest(set, wholeRepository{fake}))
	if err != nil {
		t.Fatalf("reconciling: %v", err)
	}

	newest, ok := rowFor(t, j, set, "snap-newer")
	if !ok || first.LastKnownGoodRunID != newest.RunID {
		t.Fatalf("the newer point was not adopted as the restore point: %+v, last known good %q", newest, first.LastKnownGoodRunID)
	}

	fake.snapshots["snap-older"] = repositoryPoint("snap-older", set, testDomain, newer.Add(-72*time.Hour))

	rep, err := r.Reconcile(context.Background(), adoptionRequest(set, wholeRepository{fake}))
	if err != nil {
		t.Fatalf("second pass: %v", err)
	}

	row, ok := rowFor(t, j, set, "snap-older")
	if !ok || row.Phase != state.PhaseSuccess {
		t.Fatalf("the older point was not adopted as a restore point: %+v", row)
	}

	if rep.LastKnownGoodRunID != newest.RunID {
		t.Errorf("last known good moved to %s, want it left on the newer point %s", rep.LastKnownGoodRunID, newest.RunID)
	}
}

func TestReconcile_APointTaggedForTheSetThatAppearsAfterItHasRunHereIsQuarantinedNotAdopted_1707(t *testing.T) {
	t.Parallel()

	j := journal(t)
	set := setID(t, "docs")

	own := seed(t, j, set, "run-own", []state.SnapshotPhase{
		state.PhaseSourceScan, state.PhaseSnapshotWrite, state.PhaseManifestCommitted,
		state.PhaseVerification, state.PhaseCatalogCommit, state.PhaseSuccess,
	}, map[state.SnapshotPhase]state.SnapshotRunUpdate{
		state.PhaseManifestCommitted: {SnapshotID: new("snap-own"), SourceComplete: new(true)},
		state.PhaseCatalogCommit:     {VerificationStatus: new(state.SnapshotVerificationPassed)},
	})

	fake := newFakeRepository()
	fake.snapshots["snap-own"] = backupengine.SnapshotInfo{ID: "snap-own", Source: testSource, Start: own.StartedAt}
	fake.snapshots["snap-another-writer"] = repositoryPoint("snap-another-writer", set, testDomain, own.StartedAt.Add(24*time.Hour))

	rep, err := reconciler(t, j).Reconcile(context.Background(), adoptionRequest(set, wholeRepository{fake}))
	if err != nil {
		t.Fatalf("reconciling: %v", err)
	}

	if rep.LastKnownGoodRunID != own.RunID {
		t.Errorf("last known good moved to %s, a point this catalog didn't write after the set ran here, want %s", rep.LastKnownGoodRunID, own.RunID)
	}

	row, ok := rowFor(t, j, set, "snap-another-writer")
	if !ok {
		t.Fatal("a point tagged for the set that this catalog didn't write was not reported")
	}

	if row.Phase != state.PhaseQuarantined {
		t.Errorf("the point another writer left is at %s, want %s", row.Phase, state.PhaseQuarantined)
	}

	if fake.verifyCalls != 0 {
		t.Errorf("%d verifications ran for a point the set must not adopt", fake.verifyCalls)
	}

	if _, ok := fake.snapshots["snap-another-writer"]; !ok {
		t.Error("the other writer's manifest was deleted")
	}
}

func TestReconcile_AsksTheRepositoryOnlyForThePointsTaggedWithThisSet_1707(t *testing.T) {
	t.Parallel()

	j := journal(t)
	set := setID(t, "docs")

	fake := newFakeRepository()
	fake.snapshots["snap-docs"] = repositoryPoint("snap-docs", set, testDomain, time.Date(2026, 9, 1, 3, 0, 0, 0, time.UTC))
	repo := &askingRepository{fakeRepository: fake}

	if _, err := reconciler(t, j).Reconcile(context.Background(), adoptionRequest(set, repo)); err != nil {
		t.Fatalf("reconciling: %v", err)
	}

	if len(repo.asked) != 1 {
		t.Fatalf("the pass listed the repository %d times, want once", len(repo.asked))
	}

	if got := repo.asked[0][backupengine.TagKeyBackupSet]; got != set.String() {
		t.Errorf("the pass asked for every point the repository holds (set tag %q), want only %s's", got, set)
	}

	if _, ok := rowFor(t, j, set, "snap-docs"); !ok {
		t.Error("the set's own point was not adopted through the narrowed listing")
	}
}

func TestReconcile_AnOlderAdoptedPointResumedAfterACrashDoesNotTakeLastKnownGood_1707(t *testing.T) {
	t.Parallel()

	ctx := context.Background()
	j := journal(t)
	set := setID(t, "docs")

	fake := newFakeRepository()
	newer := time.Date(2026, 9, 2, 3, 0, 0, 0, time.UTC)
	fake.snapshots["snap-newer"] = repositoryPoint("snap-newer", set, testDomain, newer)

	r := reconciler(t, j)

	if _, err := r.Reconcile(ctx, adoptionRequest(set, wholeRepository{fake})); err != nil {
		t.Fatalf("reconciling: %v", err)
	}

	newest, ok := rowFor(t, j, set, "snap-newer")
	if !ok || !newest.LastKnownGood {
		t.Fatalf("the newer point is not the restore point: %+v", newest)
	}

	older := newer.Add(-72 * time.Hour)
	fake.snapshots["snap-older"] = repositoryPoint("snap-older", set, testDomain, older)

	crashed := "adopted:" + testDomain + ":snap-older"
	if _, err := j.BeginSnapshotRun(ctx, state.SnapshotRunRequest{
		RunID:             crashed,
		IdempotencyKey:    crashed,
		Set:               set,
		SetUUID:           setUUID(set),
		Engine:            model.EngineKopia.String(),
		Domain:            testDomain,
		SourceIdentity:    "ab12cd34",
		VerificationLevel: string(model.LevelStructural),
		StartedAt:         older,
	}); err != nil {
		t.Fatalf("seeding the crashed adoption: %v", err)
	}

	for i, phase := range []state.SnapshotPhase{
		state.PhaseSourceScan, state.PhaseSnapshotWrite, state.PhaseManifestCommitted, state.PhaseVerification,
	} {
		upd := state.SnapshotRunUpdate{At: older.Add(time.Duration(i+1) * time.Second), SnapshotID: new("snap-older"), SourceComplete: new(true)}
		if err := j.AdvanceSnapshotRun(ctx, crashed, phase, upd); err != nil {
			t.Fatalf("seeding the crashed adoption at %s: %v", phase, err)
		}
	}

	rep, err := r.Reconcile(ctx, adoptionRequest(set, wholeRepository{fake}))
	if err != nil {
		t.Fatalf("the pass after the crash: %v", err)
	}

	if phaseOf(t, j, crashed) != state.PhaseSuccess {
		t.Fatalf("the interrupted adoption was not finished: %s", phaseOf(t, j, crashed))
	}

	if rep.LastKnownGoodRunID != newest.RunID {
		t.Errorf("last known good is %s after the older point's verification was resumed, want the newer point %s", rep.LastKnownGoodRunID, newest.RunID)
	}
}

func TestReconcile_AnAdoptedPointsVerdictDoesNotSayItWasInterrupted_1707(t *testing.T) {
	t.Parallel()

	j := journal(t)
	set := setID(t, "docs")

	fake := newFakeRepository()
	fake.snapshots["snap-adopted"] = repositoryPoint("snap-adopted", set, testDomain, time.Date(2026, 9, 1, 3, 0, 0, 0, time.UTC))

	rep, err := reconciler(t, j).Reconcile(context.Background(), adoptionRequest(set, wholeRepository{fake}))
	if err != nil {
		t.Fatalf("reconciling: %v", err)
	}

	v := verdictOf(t, rep, snapshotlifecycle.VerdictVerified)
	if strings.Contains(v.Reason, "interrupted") {
		t.Errorf("the verdict on a point adopted from the repository says %q, but nothing was interrupted", v.Reason)
	}
}
