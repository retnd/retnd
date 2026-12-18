package snapshotretention_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/snapshotretention"
	"github.com/retnd/retnd/core/internal/state"
)

const dailyWeeklyMonthly = "\n  - {name: daily, granularity: day, keep: 3}\n  - {name: weekly, granularity: week, keep: 2}\n  - {name: monthly, granularity: month, keep: 2}\n"

func overlappingPolicy(t *testing.T, tiers string) config.Retention {
	t.Helper()
	var r config.Retention
	if err := yaml.Unmarshal([]byte("timezone: UTC\nweek_starts_on: monday\ntiers:"+tiers), &r); err != nil {
		t.Fatalf("decoding the retention block: %v", err)
	}
	if err := config.ValidateRetention(&r); err != nil {
		t.Fatalf("config.ValidateRetention: %v", err)
	}
	return r
}

func oclock(month time.Month, day, hour int) time.Time {
	return time.Date(2026, month, day, hour, 0, 0, 0, time.UTC)
}

func addRun(t *testing.T, j *state.Journal, bs config.BackupSet, label string, when time.Time) {
	t.Helper()
	record(t, j, bs.ID, bs.UUID, runSpec{runID: "run-" + label, snapshotID: "m-" + label, startedAt: when})
}

func addFailedRun(t *testing.T, j *state.Journal, bs config.BackupSet, label string, when time.Time) {
	t.Helper()
	record(t, j, bs.ID, bs.UUID, runSpec{runID: "run-" + label, snapshotID: "m-" + label, startedAt: when, verifyFails: true})
}

func addQuarantinedRun(t *testing.T, j *state.Journal, bs config.BackupSet, label string, when time.Time) {
	t.Helper()
	ctx := context.Background()
	if _, err := j.BeginSnapshotRun(ctx, state.SnapshotRunRequest{
		RunID: "run-" + label, IdempotencyKey: "key-" + label, Set: bs.ID, SetUUID: bs.UUID, Engine: "kopia",
		Domain: "nas-primary", SourceIdentity: "sha256:" + bs.UUID, VerificationLevel: "structural", StartedAt: when,
	}); err != nil {
		t.Fatalf("BeginSnapshotRun(%s): %v", label, err)
	}
	manifest := "m-" + label
	why := "nothing in this catalog accounts for it"
	if err := j.AdvanceSnapshotRun(ctx, "run-"+label, state.PhaseQuarantined, state.SnapshotRunUpdate{SnapshotID: &manifest, Reason: &why, At: when.Add(time.Minute)}); err != nil {
		t.Fatalf("AdvanceSnapshotRun(%s -> QUARANTINED): %v", label, err)
	}
}

func runStates(t *testing.T, j *state.Journal, uuid string) map[string]state.SnapshotRun {
	t.Helper()
	runs, err := j.ListSnapshotRuns(context.Background(), uuid, 5000)
	if err != nil {
		t.Fatalf("ListSnapshotRuns: %v", err)
	}
	out := map[string]state.SnapshotRun{}
	for _, r := range runs {
		out[r.RunID] = r
	}
	return out
}

func manifests(labels ...string) []string {
	out := make([]string, len(labels))
	for i, l := range labels {
		out[i] = "m-" + l
	}
	sort.Strings(out)
	return out
}

func assertNothingTouched(t *testing.T, j *state.Journal, uuid string, repo *fakeRepository) {
	t.Helper()
	if got := repo.deletedIDs(); len(got) != 0 {
		t.Errorf("the repository was asked to delete %v, want nothing", got)
	}
	for id, run := range runStates(t, j, uuid) {
		if run.Phase == state.PhaseDeleted || run.DeleteRequestedAt != nil {
			t.Errorf("run %s is at %s with delete intent %v, want it untouched", id, run.Phase, run.DeleteRequestedAt)
		}
	}
}

func fiveDaily(t *testing.T, uuid string) (*state.Journal, config.BackupSet) {
	t.Helper()
	j := openCatalog(t)
	bs := backupSet(t, mustSet(t, "production", "postgres"), uuid, additionalPolicy(t, additionalDaily(2)))
	for n := 4; n >= 0; n-- {
		addRun(t, j, bs, fmt.Sprintf("d%d", n), pruneNow.AddDate(0, 0, -n).Add(-3*time.Hour))
	}
	return j, bs
}

func TestApplyDeletesExactlyTheConfirmedPlan_1699(t *testing.T) {
	ctx := context.Background()
	j, bs := fiveDaily(t, "uuid-confirmed")
	repo := newFakeRepository()
	p := snapshotretention.Pruner{Catalog: j, Repository: repo}

	plan, err := p.Decide(ctx, pruneNow, bs)
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	if got := deletes(plan); !reflect.DeepEqual(got, manifests("d2", "d3", "d4")) {
		t.Fatalf("the plan deletes %v, want d2, d3 and d4", got)
	}
	applied, err := p.Apply(ctx, pruneNow, bs, plan)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if got := repo.deletedIDs(); !reflect.DeepEqual(got, deletes(plan)) {
		t.Errorf("the repository removed %v, want exactly the confirmed %v", got, deletes(plan))
	}
	if got := deletes(applied); !reflect.DeepEqual(got, deletes(plan)) {
		t.Errorf("the pass reports %v deleted, want %v", got, deletes(plan))
	}
}

func TestApplyRefusesAndDeletesNothingWhenThePlanNoLongerHolds_1699(t *testing.T) {
	ctx := context.Background()

	cases := []struct {
		name string
		run  func(t *testing.T, j *state.Journal, bs config.BackupSet, plan []snapshotretention.Verdict) (config.BackupSet, []snapshotretention.Verdict)
	}{
		{"a newer run arrived", func(t *testing.T, j *state.Journal, bs config.BackupSet, plan []snapshotretention.Verdict) (config.BackupSet, []snapshotretention.Verdict) {
			addRun(t, j, bs, "late", pruneNow.Add(-time.Hour))
			return bs, plan
		}},
		{"a hold landed on a planned delete", func(t *testing.T, j *state.Journal, bs config.BackupSet, plan []snapshotretention.Verdict) (config.BackupSet, []snapshotretention.Verdict) {
			if _, err := j.PlaceSnapshotHold(ctx, state.SnapshotHoldRequest{HoldID: "hold-1", RunID: "run-d3", Reason: "incident", PlacedBy: "ops", At: pruneNow}); err != nil {
				t.Fatalf("PlaceSnapshotHold: %v", err)
			}
			return bs, plan
		}},
		{"the policy keeps one more", func(t *testing.T, j *state.Journal, bs config.BackupSet, plan []snapshotretention.Verdict) (config.BackupSet, []snapshotretention.Verdict) {
			bs.Retention = additionalPolicy(t, additionalDaily(3))
			return bs, plan
		}},
		{"the confirmed plan names one delete fewer", func(t *testing.T, j *state.Journal, bs config.BackupSet, plan []snapshotretention.Verdict) (config.BackupSet, []snapshotretention.Verdict) {
			var fewer []snapshotretention.Verdict
			for _, v := range plan {
				if v.Snapshot != "m-d3" {
					fewer = append(fewer, v)
				}
			}
			return bs, fewer
		}},
		{"the confirmed plan names a snapshot the set keeps", func(t *testing.T, j *state.Journal, bs config.BackupSet, plan []snapshotretention.Verdict) (config.BackupSet, []snapshotretention.Verdict) {
			forged := append([]snapshotretention.Verdict(nil), plan...)
			for i := range forged {
				if forged[i].Snapshot == "m-d1" {
					forged[i].Action = snapshotretention.Delete
				}
			}
			return bs, forged
		}},
		{"the confirmed plan is empty", func(t *testing.T, j *state.Journal, bs config.BackupSet, plan []snapshotretention.Verdict) (config.BackupSet, []snapshotretention.Verdict) {
			return bs, nil
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			j, bs := fiveDaily(t, "uuid-stale")
			repo := newFakeRepository()
			p := snapshotretention.Pruner{Catalog: j, Repository: repo}
			plan, err := p.Decide(ctx, pruneNow, bs)
			if err != nil {
				t.Fatalf("Decide: %v", err)
			}
			if len(deletes(plan)) == 0 {
				t.Fatal("the fixture plans no delete, so this proves nothing")
			}
			nowBS, confirmed := tc.run(t, j, bs, plan)

			_, err = p.Apply(ctx, pruneNow, nowBS, confirmed)
			if !errors.Is(err, snapshotretention.ErrPlanChanged) {
				t.Fatalf("Apply = %v, want ErrPlanChanged", err)
			}
			assertNothingTouched(t, j, bs.UUID, repo)
		})
	}
}

func TestApplyRefusesWhenTheSelectionChangedBetweenPlanAndApply_1699(t *testing.T) {
	ctx := context.Background()
	j := openCatalog(t)
	extra := additionalPolicy(t, "\n  - {name: daily, granularity: day, keep: 2}\n  - {name: weekly, granularity: week, keep: 2}\n")
	bs := backupSet(t, mustSet(t, "production", "postgres"), "uuid-selection", extra)
	for n := 13; n >= 0; n-- {
		addRun(t, j, bs, fmt.Sprintf("d%02d", n), pruneNow.AddDate(0, 0, -n).Add(-3*time.Hour))
	}
	repo := newFakeRepository()
	p := snapshotretention.Pruner{Catalog: j, Repository: repo}
	plan, err := p.Decide(ctx, pruneNow, bs)
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	flipped := bs
	flipped.Retention = overlappingPolicy(t, "\n  - {name: daily, granularity: day, keep: 2}\n  - {name: weekly, granularity: week, keep: 2}\n")
	other, err := p.Decide(ctx, pruneNow, flipped)
	if err != nil {
		t.Fatalf("Decide (overlapping): %v", err)
	}
	if reflect.DeepEqual(deletes(plan), deletes(other)) {
		t.Fatalf("the two selections plan the same deletes %v, so the fixture proves nothing", deletes(plan))
	}
	if _, err := p.Apply(ctx, pruneNow, flipped, plan); !errors.Is(err, snapshotretention.ErrPlanChanged) {
		t.Fatalf("Apply under the other selection = %v, want ErrPlanChanged", err)
	}
	assertNothingTouched(t, j, bs.UUID, repo)
}

func TestAFutureDatedSnapshotIsNeverDeleted_1699(t *testing.T) {
	ctx := context.Background()
	policies := map[string]config.Retention{
		"additional":  additionalPolicy(t, additionalDaily(2)),
		"overlapping": overlappingPolicy(t, "\n  - {name: daily, granularity: day, keep: 2}\n"),
	}
	for name, policy := range policies {
		t.Run(name, func(t *testing.T) {
			j := openCatalog(t)
			bs := backupSet(t, mustSet(t, "production", "postgres"), "uuid-future-"+name, policy)
			addRun(t, j, bs, "skewed", pruneNow.AddDate(0, 0, 2))
			addRun(t, j, bs, "d1", pruneNow.AddDate(0, 0, -1))
			addRun(t, j, bs, "d0", pruneNow.Add(-time.Hour))
			repo := newFakeRepository()
			p := snapshotretention.Pruner{Catalog: j, Repository: repo}

			applied, err := applyPlanned(ctx, p, pruneNow, bs)
			if err != nil {
				t.Fatalf("Apply: %v", err)
			}
			v := verdictFor(t, applied, "m-skewed")
			if v.Action == snapshotretention.Delete {
				t.Errorf("m-skewed is %s (%s), want it never a delete: a snapshot dated after now has no proof of a fallback", v.Action, v.Reason)
			}
			for _, id := range repo.deletedIDs() {
				if id == "m-skewed" {
					t.Error("the repository was asked to delete the snapshot dated after now")
				}
			}
		})
	}
}

func TestADeleteIsRefusedWhenTheSnapshotThatTookItsSlotIsNotInTheRepository_1699(t *testing.T) {
	ctx := context.Background()
	j := openCatalog(t)
	policy := additionalPolicy(t, "\n  - {name: daily, granularity: day, keep: 1}\n  - {name: weekly, granularity: week, keep: 1}\n")
	bs := backupSet(t, mustSet(t, "production", "postgres"), "uuid-holder-missing", policy)
	addRun(t, j, bs, "older", oclock(time.September, 3, 9))
	addRun(t, j, bs, "holder", oclock(time.September, 4, 9))
	addRun(t, j, bs, "today", oclock(time.September, 12, 9))
	repo := newFakeRepository()
	p := snapshotretention.Pruner{Catalog: j, Repository: repo}

	plan, err := p.Decide(ctx, pruneNow, bs)
	if err != nil {
		t.Fatalf("Decide: %v", err)
	}
	older := verdictFor(t, plan, "m-older")
	if older.Action != snapshotretention.Delete || older.DisplacedBy != "run-holder" {
		t.Fatalf("m-older is %s displaced by %q (%s), want a DELETE whose slot went to run-holder", older.Action, older.DisplacedBy, older.Reason)
	}

	repo.missing[backupengine.SnapshotID("m-holder")] = true
	applied, err := p.Apply(ctx, pruneNow, bs, plan)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if v := verdictFor(t, applied, "m-older"); v.Action != snapshotretention.Refuse || !strings.Contains(v.Reason, "m-holder") {
		t.Errorf("m-older: %s (%s), want a REFUSE naming m-holder, the fallback that is not in the repository", v.Action, v.Reason)
	}
	if got := repo.deletedIDs(); len(got) != 0 {
		t.Errorf("the repository was asked to delete %v, want nothing", got)
	}
}

type crashSentinel struct{}

func crashed(fn func()) (did bool) {
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(crashSentinel); !ok {
				panic(r)
			}
			did = true
		}
	}()
	fn()
	return false
}

type crashingRepository struct {
	*fakeRepository
	beforeDelete func(backupengine.SnapshotID)
}

func (r crashingRepository) DeleteSnapshot(ctx context.Context, id backupengine.SnapshotID) error {
	if r.beforeDelete != nil {
		r.beforeDelete(id)
	}
	return r.fakeRepository.DeleteSnapshot(ctx, id)
}

type crashingCatalog struct {
	*state.Journal
	onMark func(runID string)
}

func (c crashingCatalog) MarkSnapshotDeleteRequested(ctx context.Context, runID string, at time.Time) error {
	if c.onMark != nil {
		c.onMark(runID)
	}
	return c.Journal.MarkSnapshotDeleteRequested(ctx, runID, at)
}

func TestCrashAfterTheIntentAndBeforeTheDeleteIsSettledByTheNextConfirmedPass_1699(t *testing.T) {
	ctx := context.Background()
	j, bs := fiveDaily(t, "uuid-crash-intent")
	repo := newFakeRepository()

	dies := crashingRepository{fakeRepository: repo, beforeDelete: func(backupengine.SnapshotID) { panic(crashSentinel{}) }}
	first := snapshotretention.Pruner{Catalog: j, Repository: dies}
	if !crashed(func() { _, _ = applyPlanned(ctx, first, pruneNow, bs) }) {
		t.Fatal("the pass did not reach the delete, so the crash cell is not exercised")
	}
	states := runStates(t, j, bs.UUID)
	if states["run-d4"].DeleteRequestedAt == nil {
		t.Fatal("the intent was not durable before the repository was asked")
	}
	if got := repo.deletedIDs(); len(got) != 0 {
		t.Fatalf("the crash left %v deleted, want nothing yet", got)
	}

	second := snapshotretention.Pruner{Catalog: j, Repository: repo}
	if _, err := applyPlanned(ctx, second, pruneNow, bs); err != nil {
		t.Fatalf("the next pass: %v", err)
	}
	if got := repo.deletedIDs(); !reflect.DeepEqual(got, manifests("d2", "d3", "d4")) {
		t.Errorf("after the next pass the repository removed %v, want d2, d3, d4 once each", got)
	}
	after := runStates(t, j, bs.UUID)
	for _, id := range []string{"run-d2", "run-d3", "run-d4"} {
		if after[id].Phase != state.PhaseDeleted {
			t.Errorf("%s is at %s, want %s", id, after[id].Phase, state.PhaseDeleted)
		}
	}
	for _, id := range []string{"run-d0", "run-d1"} {
		if after[id].Phase != state.PhaseSuccess || after[id].DeleteRequestedAt != nil {
			t.Errorf("%s is at %s with intent %v, want it untouched", id, after[id].Phase, after[id].DeleteRequestedAt)
		}
	}
}

func TestCrashAfterTheIntentThenAWiderPolicyNeverDeletesAndWithdrawsTheIntent_1699(t *testing.T) {
	ctx := context.Background()
	j, bs := fiveDaily(t, "uuid-crash-wider")
	repo := newFakeRepository()
	dies := crashingRepository{fakeRepository: repo, beforeDelete: func(backupengine.SnapshotID) { panic(crashSentinel{}) }}
	if !crashed(func() { _, _ = applyPlanned(ctx, snapshotretention.Pruner{Catalog: j, Repository: dies}, pruneNow, bs) }) {
		t.Fatal("the pass did not reach the delete")
	}

	wider := bs
	wider.Retention = additionalPolicy(t, additionalDaily(4))
	if _, err := applyPlanned(ctx, snapshotretention.Pruner{Catalog: j, Repository: repo}, pruneNow, wider); err != nil {
		t.Fatalf("the next pass: %v", err)
	}
	if got := repo.deletedIDs(); !reflect.DeepEqual(got, manifests("d4")) {
		t.Errorf("the repository removed %v, want only d4, the one snapshot the wider policy still releases", got)
	}
	after := runStates(t, j, bs.UUID)
	if after["run-d4"].Phase != state.PhaseDeleted {
		t.Errorf("run-d4 is at %s, want %s", after["run-d4"].Phase, state.PhaseDeleted)
	}
}

func TestCrashAfterTheIntentThenAPolicyThatKeepsItWithdrawsTheIntent_1699(t *testing.T) {
	ctx := context.Background()
	j, bs := fiveDaily(t, "uuid-crash-keeps")
	repo := newFakeRepository()
	dies := crashingRepository{fakeRepository: repo, beforeDelete: func(backupengine.SnapshotID) { panic(crashSentinel{}) }}
	if !crashed(func() { _, _ = applyPlanned(ctx, snapshotretention.Pruner{Catalog: j, Repository: dies}, pruneNow, bs) }) {
		t.Fatal("the pass did not reach the delete")
	}

	wider := bs
	wider.Retention = additionalPolicy(t, additionalDaily(5))
	if _, err := applyPlanned(ctx, snapshotretention.Pruner{Catalog: j, Repository: repo}, pruneNow, wider); err != nil {
		t.Fatalf("the next pass: %v", err)
	}
	if got := repo.deletedIDs(); len(got) != 0 {
		t.Errorf("the repository removed %v, want nothing: every run is kept now", got)
	}
	run := runStates(t, j, bs.UUID)["run-d4"]
	if run.Phase != state.PhaseSuccess || run.DeleteRequestedAt != nil {
		t.Errorf("run-d4 is at %s with intent %v, want SUCCESS with the stale intent withdrawn", run.Phase, run.DeleteRequestedAt)
	}
}

func TestCrashAfterTheDeleteAndBeforeItIsRecordedNeverDeletesTwiceOrMore_1699(t *testing.T) {
	ctx := context.Background()
	j, bs := fiveDaily(t, "uuid-crash-record")
	repo := newFakeRepository()
	repo.onDelete = func(backupengine.SnapshotID) { panic(crashSentinel{}) }
	if !crashed(func() { _, _ = applyPlanned(ctx, snapshotretention.Pruner{Catalog: j, Repository: repo}, pruneNow, bs) }) {
		t.Fatal("the pass did not reach the first delete")
	}
	if got := repo.deletedIDs(); !reflect.DeepEqual(got, manifests("d4")) {
		t.Fatalf("the crash left %v removed, want only d4", got)
	}
	if run := runStates(t, j, bs.UUID)["run-d4"]; run.Phase != state.PhaseSuccess || run.DeleteRequestedAt == nil {
		t.Fatalf("run-d4 is at %s with intent %v, want SUCCESS with the intent that makes the loss decidable", run.Phase, run.DeleteRequestedAt)
	}

	repo.onDelete = nil
	if _, err := applyPlanned(ctx, snapshotretention.Pruner{Catalog: j, Repository: repo}, pruneNow, bs); err != nil {
		t.Fatalf("the next pass: %v", err)
	}
	got := repo.deletedIDs()
	if !reflect.DeepEqual(got, manifests("d2", "d3", "d4")) {
		t.Errorf("the repository removed %v, want d2, d3, d4 and no manifest twice", got)
	}
	after := runStates(t, j, bs.UUID)
	for _, id := range []string{"run-d2", "run-d3", "run-d4"} {
		if after[id].Phase != state.PhaseDeleted {
			t.Errorf("%s is at %s, want %s", id, after[id].Phase, state.PhaseDeleted)
		}
	}
}

func TestCrashBetweenTwoDeletesLeavesTheSecondUntouchedUntilItIsConfirmedAgain_1699(t *testing.T) {
	ctx := context.Background()
	j, bs := fiveDaily(t, "uuid-crash-between")
	repo := newFakeRepository()
	marks := 0
	dies := crashingCatalog{Journal: j, onMark: func(string) {
		marks++
		if marks == 2 {
			panic(crashSentinel{})
		}
	}}
	if !crashed(func() {
		_, _ = applyPlanned(ctx, snapshotretention.Pruner{Catalog: dies, Repository: repo}, pruneNow, bs)
	}) {
		t.Fatal("the pass did not reach the second delete")
	}
	states := runStates(t, j, bs.UUID)
	if states["run-d4"].Phase != state.PhaseDeleted {
		t.Fatalf("run-d4 is at %s, want %s: the first delete was complete", states["run-d4"].Phase, state.PhaseDeleted)
	}
	if states["run-d3"].Phase != state.PhaseSuccess || states["run-d3"].DeleteRequestedAt != nil {
		t.Fatalf("run-d3 is at %s with intent %v, want it untouched", states["run-d3"].Phase, states["run-d3"].DeleteRequestedAt)
	}
	if got := repo.deletedIDs(); !reflect.DeepEqual(got, manifests("d4")) {
		t.Fatalf("the crash left %v removed, want only d4", got)
	}

	if _, err := applyPlanned(ctx, snapshotretention.Pruner{Catalog: j, Repository: repo}, pruneNow, bs); err != nil {
		t.Fatalf("the next pass: %v", err)
	}
	if got := repo.deletedIDs(); !reflect.DeepEqual(got, manifests("d2", "d3", "d4")) {
		t.Errorf("the repository removed %v, want d2, d3, d4 once each", got)
	}
}

func TestEveryDeleteLeavesAnAuditRecord_1699(t *testing.T) {
	ctx := context.Background()
	j, bs := fiveDaily(t, "uuid-audit")
	repo := newFakeRepository()
	applied, err := applyPlanned(ctx, snapshotretention.Pruner{Catalog: j, Repository: repo}, pruneNow, bs)
	if err != nil {
		t.Fatalf("Apply: %v", err)
	}
	if len(deletes(applied)) != 3 {
		t.Fatalf("the pass deleted %v, want three", deletes(applied))
	}
	for _, id := range []string{"run-d2", "run-d3", "run-d4"} {
		run, err := j.GetSnapshotRun(ctx, id)
		if err != nil {
			t.Fatalf("GetSnapshotRun(%s): %v", id, err)
		}
		if run.Phase != state.PhaseDeleted || run.DeleteRequestedAt == nil {
			t.Errorf("%s is at %s with intent %v, want DELETED with the intent time kept", id, run.Phase, run.DeleteRequestedAt)
		}
		transitions, err := j.SnapshotRunTransitions(ctx, id)
		if err != nil {
			t.Fatalf("SnapshotRunTransitions(%s): %v", id, err)
		}
		last := transitions[len(transitions)-1]
		if last.To != state.PhaseDeleted || strings.TrimSpace(last.Detail) == "" {
			t.Errorf("%s: last transition is %s with detail %q, want a DELETED edge that says why", id, last.To, last.Detail)
		}
	}
}
