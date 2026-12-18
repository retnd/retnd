package snapshotretention_test

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/snapshotretention"
	"github.com/retnd/retnd/core/internal/state"
)

type seededRun struct {
	label string
	at    time.Time
	kind  string
}

func seed(t *testing.T, j *state.Journal, bs config.BackupSet, runs []seededRun) {
	t.Helper()
	sort.SliceStable(runs, func(i, k int) bool { return runs[i].at.Before(runs[k].at) })
	for _, r := range runs {
		switch r.kind {
		case "failed":
			addFailedRun(t, j, bs, r.label, r.at)
		case "quarantined":
			addQuarantinedRun(t, j, bs, r.label, r.at)
		default:
			addRun(t, j, bs, r.label, r.at)
		}
	}
}

func daysBack(prefix string, from, to int) []seededRun {
	var out []seededRun
	for n := from; n <= to; n++ {
		out = append(out, seededRun{label: fmt.Sprintf("%s%03d", prefix, n), at: pruneNow.AddDate(0, 0, -n).Add(-3 * time.Hour)})
	}
	return out
}

type tenManifestScenario struct {
	name        string
	build       func(t *testing.T, j *state.Journal, bs config.BackupSet, repo *fakeRepository)
	wantDeleted []string
}

func dayLabel(month time.Month, day int) string {
	return fmt.Sprintf("%02d%02d", int(month), day)
}

func tenManifestScenarios() []tenManifestScenario {
	return []tenManifestScenario{
		{
			name: "one hundred days of daily backups",
			build: func(t *testing.T, j *state.Journal, bs config.BackupSet, _ *fakeRepository) {
				seed(t, j, bs, daysBack("n", 0, 99))
			},
			wantDeleted: func() []string {
				kept := map[int]bool{0: true, 1: true, 2: true, 6: true, 12: true, 13: true, 43: true}
				var out []string
				for n := range 100 {
					if !kept[n] {
						out = append(out, fmt.Sprintf("n%03d", n))
					}
				}
				return manifests(out...)
			}(),
		},
		{
			name: "a week end that is also a month end, and a daily slot that is also both",
			build: func(t *testing.T, j *state.Journal, bs config.BackupSet, _ *fakeRepository) {
				seed(t, j, bs, []seededRun{
					{label: "a", at: oclock(time.September, 12, 9)}, {label: "b", at: oclock(time.September, 6, 9)}, {label: "c", at: oclock(time.August, 31, 9)},
					{label: "d", at: oclock(time.August, 30, 9)}, {label: "e", at: oclock(time.August, 25, 9)}, {label: "f", at: oclock(time.August, 20, 9)},
				})
			},
			wantDeleted: manifests("e"),
		},
		{
			name: "a hold on a snapshot no tier keeps",
			build: func(t *testing.T, j *state.Journal, bs config.BackupSet, _ *fakeRepository) {
				runs := daysBack("n", 0, 19)
				for i := range runs {
					runs[i].label = runs[i].label[:1] + runs[i].label[2:]
				}
				seed(t, j, bs, runs)
				if _, err := j.PlaceSnapshotHold(context.Background(), state.SnapshotHoldRequest{
					HoldID: "hold-1", RunID: "run-n15", Reason: "incident 8812", PlacedBy: "ops@example.com", At: pruneNow.Add(-time.Hour),
				}); err != nil {
					t.Fatalf("PlaceSnapshotHold: %v", err)
				}
			},
			wantDeleted: manifests("n03", "n04", "n05", "n07", "n08", "n09", "n10", "n11", "n14", "n16", "n17", "n18", "n19"),
		},
		{
			name: "a failed and a quarantined run newer than every valid one",
			build: func(t *testing.T, j *state.Journal, bs config.BackupSet, _ *fakeRepository) {
				runs := daysBack("n", 0, 6)
				runs[0].kind = "failed"
				runs[1].kind = "quarantined"
				for i := range runs {
					runs[i].label = runs[i].label[:1] + runs[i].label[2:]
				}
				seed(t, j, bs, runs)
			},
			wantDeleted: manifests("n05"),
		},
		{
			name: "several runs on the same days",
			build: func(t *testing.T, j *state.Journal, bs config.BackupSet, _ *fakeRepository) {
				seed(t, j, bs, []seededRun{
					{label: "a", at: oclock(time.September, 12, 6)}, {label: "b", at: oclock(time.September, 12, 9)}, {label: "c", at: oclock(time.September, 12, 11)},
					{label: "d", at: oclock(time.September, 11, 8)}, {label: "e", at: oclock(time.September, 11, 20)}, {label: "f", at: oclock(time.September, 10, 10)},
					{label: "g", at: oclock(time.September, 9, 10)},
				})
			},
			wantDeleted: manifests("a", "b", "d", "g"),
		},
		{
			name: "a set that stopped backing up forty days ago",
			build: func(t *testing.T, j *state.Journal, bs config.BackupSet, _ *fakeRepository) {
				var runs []seededRun
				for at := oclock(time.July, 1, 9); !at.After(oclock(time.August, 3, 9)); at = at.AddDate(0, 0, 1) {
					runs = append(runs, seededRun{label: dayLabel(at.Month(), at.Day()), at: at})
				}
				seed(t, j, bs, runs)
			},
			wantDeleted: func() []string {
				kept := map[string]bool{"0803": true, "0802": true, "0801": true, "0726": true, "0719": true, "0731": true}
				var out []string
				for at := oclock(time.July, 1, 9); !at.After(oclock(time.August, 3, 9)); at = at.AddDate(0, 0, 1) {
					if l := dayLabel(at.Month(), at.Day()); !kept[l] {
						out = append(out, l)
					}
				}
				return manifests(out...)
			}(),
		},
		{
			name: "empty weeks and months between sparse backups",
			build: func(t *testing.T, j *state.Journal, bs config.BackupSet, _ *fakeRepository) {
				var runs []seededRun
				for _, d := range []struct {
					month time.Month
					day   int
				}{{time.September, 12}, {time.August, 20}, {time.August, 1}, {time.June, 15}, {time.March, 20}, {time.March, 3}, {time.January, 10}} {
					runs = append(runs, seededRun{label: dayLabel(d.month, d.day), at: oclock(d.month, d.day, 9)})
				}
				seed(t, j, bs, runs)
			},
			wantDeleted: manifests("0303"),
		},
		{
			name: "the only valid backups sit behind failed ones",
			build: func(t *testing.T, j *state.Journal, bs config.BackupSet, _ *fakeRepository) {
				var runs []seededRun
				for n := range 5 {
					runs = append(runs, seededRun{label: fmt.Sprintf("n%02d", n), at: pruneNow.AddDate(0, 0, -n).Add(-3 * time.Hour), kind: "failed"})
				}
				for _, n := range []int{5, 6, 20} {
					runs = append(runs, seededRun{label: fmt.Sprintf("n%02d", n), at: pruneNow.AddDate(0, 0, -n).Add(-3 * time.Hour)})
				}
				seed(t, j, bs, runs)
			},
			wantDeleted: nil,
		},
		{
			name: "a single backup",
			build: func(t *testing.T, j *state.Journal, bs config.BackupSet, _ *fakeRepository) {
				addRun(t, j, bs, "only", pruneNow.Add(-3*time.Hour))
			},
			wantDeleted: nil,
		},
		{
			name: "the advertised restore point is not in the repository",
			build: func(t *testing.T, j *state.Journal, bs config.BackupSet, repo *fakeRepository) {
				runs := daysBack("n", 0, 5)
				for i := range runs {
					runs[i].label = runs[i].label[:1] + runs[i].label[2:]
				}
				seed(t, j, bs, runs)
				repo.missing[backupengine.SnapshotID("m-n00")] = true
			},
			wantDeleted: nil,
		},
	}
}

func tenManifestSet(t *testing.T, n int) (*state.Journal, config.BackupSet) {
	t.Helper()
	j := openCatalog(t)
	return j, backupSet(t, mustSet(t, "production", "postgres"), fmt.Sprintf("uuid-ten-%d", n), additionalPolicy(t, dailyWeeklyMonthly))
}

func TestTenManifestsTheApplyNeverDeletesAFallbackOrMoreThanTheConfirmedPlan_1699(t *testing.T) {
	ctx := context.Background()
	scenarios := tenManifestScenarios()
	if len(scenarios) != 10 {
		t.Fatalf("%d scenarios, want ten", len(scenarios))
	}
	for i, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			j, bs := tenManifestSet(t, i)
			repo := newFakeRepository()
			sc.build(t, j, bs, repo)
			p := snapshotretention.Pruner{Catalog: j, Repository: repo}

			plan, previewBefore, err := p.Preview(ctx, pruneNow, bs)
			if err != nil {
				t.Fatalf("Preview: %v", err)
			}
			if got := deletes(plan); !equalIDs(got, sc.wantDeleted) {
				t.Fatalf("the plan deletes %v, want %v", got, sc.wantDeleted)
			}
			phasesBefore := runStates(t, j, bs.UUID)
			keptBefore := keptRuns(plan)

			applied, err := p.Apply(ctx, pruneNow, bs, plan)
			if err != nil {
				t.Fatalf("Apply: %v", err)
			}
			if got := repo.deletedIDs(); !equalIDs(got, sc.wantDeleted) {
				t.Errorf("the repository removed %v, want exactly the confirmed %v", got, sc.wantDeleted)
			}
			if got := deletes(applied); !equalIDs(got, sc.wantDeleted) {
				t.Errorf("the pass reports %v deleted, want %v", got, sc.wantDeleted)
			}

			deleted := map[string]bool{}
			for _, id := range repo.deletedIDs() {
				deleted[id] = true
			}
			phasesAfter := runStates(t, j, bs.UUID)
			for id, before := range phasesBefore {
				after := phasesAfter[id]
				switch {
				case deleted[before.SnapshotID] && after.Phase != state.PhaseDeleted:
					t.Errorf("%s was removed from the repository and its row says %s", id, after.Phase)
				case !deleted[before.SnapshotID] && after.Phase != before.Phase:
					t.Errorf("%s was not deleted and its row moved from %s to %s", id, before.Phase, after.Phase)
				}
			}

			planAfter, previewAfter, err := p.Preview(ctx, pruneNow, bs)
			if err != nil {
				t.Fatalf("Preview after: %v", err)
			}
			if got := deletes(planAfter); len(got) != 0 {
				t.Errorf("a second plan still wants to delete %v", got)
			}
			if got := keptRuns(planAfter); !reflect.DeepEqual(got, keptBefore) {
				t.Errorf("the kept set changed across the apply: before %v, after %v, so a released snapshot was needed after all", keptBefore, got)
			}
			if !reflect.DeepEqual(previewBefore, previewAfter) {
				t.Errorf("a tier slot changed hands across the apply:\nbefore %+v\nafter  %+v", previewBefore, previewAfter)
			}
			for _, ts := range previewAfter {
				for _, slot := range ts.Slots {
					if slot.Artifact != nil && deleted[slot.Artifact.Name] {
						t.Errorf("the %s slot %d holder %s was deleted", ts.Tier, slot.Number, slot.Artifact.Name)
					}
				}
			}
			if lkg, err := j.LastKnownGoodSnapshot(ctx, bs.UUID); err == nil && deleted[lkg.SnapshotID] {
				t.Errorf("the advertised restore point %s was deleted", lkg.SnapshotID)
			}
		})

		t.Run(sc.name+" with the set moving after the plan", func(t *testing.T) {
			j, bs := tenManifestSet(t, 100+i)
			repo := newFakeRepository()
			sc.build(t, j, bs, repo)
			p := snapshotretention.Pruner{Catalog: j, Repository: repo}
			plan, err := p.Decide(ctx, pruneNow, bs)
			if err != nil {
				t.Fatalf("Decide: %v", err)
			}

			addRun(t, j, bs, "arrived", pruneNow.Add(-30*time.Minute))
			if _, err := p.Apply(ctx, pruneNow, bs, plan); !errors.Is(err, snapshotretention.ErrPlanChanged) {
				t.Fatalf("Apply after a new run arrived = %v, want ErrPlanChanged", err)
			}
			assertNothingTouched(t, j, bs.UUID, repo)

			planned := deletes(plan)
			if len(planned) == 0 {
				return
			}
			var heldRun string
			for _, v := range plan {
				if v.Action == snapshotretention.Delete {
					heldRun = v.Run
					break
				}
			}
			fresh, err := p.Decide(ctx, pruneNow, bs)
			if err != nil {
				t.Fatalf("Decide: %v", err)
			}
			if _, err := j.PlaceSnapshotHold(ctx, state.SnapshotHoldRequest{HoldID: "hold-late", RunID: heldRun, Reason: "late", PlacedBy: "ops", At: pruneNow}); err != nil {
				t.Fatalf("PlaceSnapshotHold: %v", err)
			}
			if _, err := p.Apply(ctx, pruneNow, bs, fresh); !errors.Is(err, snapshotretention.ErrPlanChanged) {
				t.Fatalf("Apply after a hold landed = %v, want ErrPlanChanged", err)
			}
			if got := repo.deletedIDs(); len(got) != 0 {
				t.Errorf("the repository was asked to delete %v, want nothing", got)
			}
		})
	}
}

func equalIDs(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	x := append([]string(nil), a...)
	y := append([]string(nil), b...)
	sort.Strings(x)
	sort.Strings(y)
	return reflect.DeepEqual(append([]string{}, x...), append([]string{}, y...))
}

func keptRuns(plan []snapshotretention.Verdict) []string {
	var out []string
	for _, v := range plan {
		if v.Action == snapshotretention.Keep {
			out = append(out, v.Run)
		}
	}
	sort.Strings(out)
	return out
}
