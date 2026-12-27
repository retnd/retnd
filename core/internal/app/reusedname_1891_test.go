package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/health"
	"github.com/retnd/retnd/core/internal/lifecycle"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/state"
	"github.com/retnd/retnd/core/internal/transport"
)

type pruningTransport1891 struct{ *refusingTransport }

func (p pruningTransport1891) List(ctx context.Context, source transport.Source) ([]transport.RemoteArtifact, error) {
	listed, err := p.refusingTransport.List(ctx, source)
	if err != nil {
		return nil, err
	}
	var out []transport.RemoteArtifact
	for _, a := range listed {
		excluded := false
		for _, dir := range source.ExcludePaths {
			excluded = excluded || strings.HasPrefix(a.Path, strings.Trim(dir, "/")+"/")
		}
		if !excluded {
			out = append(out, a)
		}
	}
	return out, nil
}

const dailyPath1891 = "logs/daily.dump"

type rowKind1891 struct {
	name                      string
	readOnly, deleteFails     bool
	before, flagged, restored lifecycle.State
}

var rowKinds1891 = []rowKind1891{
	{"complete", false, false, lifecycle.Complete, lifecycle.QuarantinedLost, lifecycle.Complete},
	{"remote delete pending", false, true, lifecycle.RemoteDeletePending, lifecycle.Quarantined, lifecycle.Committed},
	{"read-only", true, false, lifecycle.RemoteRetained, lifecycle.Quarantined, lifecycle.RemoteRetained},
}

type world1891 struct {
	svc     *Service
	tr      pruningTransport1891
	journal *state.Journal
	bs      config.BackupSet
	daily   model.ArtifactID
	hour    int
}

func newWorld1891(t *testing.T, kind rowKind1891) *world1891 {
	t.Helper()
	bs := testBackupSet(t, t.TempDir())
	bs.StaleAfter = mustParseDuration(t, "72h")
	bs.ReadOnly = kind.readOnly
	daily, err := model.NewArtifactID(bs.ID, "daily.dump")
	if err != nil {
		t.Fatal(err)
	}
	w := &world1891{tr: pruningTransport1891{newRefusingTransport()}, journal: openJournal(t), bs: bs, daily: daily}
	w.tr.put(dailyPath1891, "day 0", epoch.Unix())
	w.tr.put("keep.dump", "the backup that matters", epoch.Unix())
	if kind.deleteFails {
		w.tr.deleteErr = errors.New("the remote refuses the delete")
	}
	w.configure(t, nil)
	w.cycle(t)
	w.tr.deleteErr = nil
	w.wantState(t, kind.before)
	return w
}

func newFlaggedWorld1891(t *testing.T, kind rowKind1891) *world1891 {
	t.Helper()
	w := newWorld1891(t, kind)
	deleteByRetention1707(t, w.journal, w.daily)
	w.writeDaily()
	w.cycle(t)
	w.wantState(t, kind.flagged)
	return w
}

func (w *world1891) configure(t *testing.T, change func(*config.BackupSet)) {
	t.Helper()
	if change != nil {
		change(&w.bs)
	}
	w.svc = New(testConfig(t, testSource("production", w.bs)), w.journal, w.tr, nil)
}

func (w *world1891) writeDaily() {
	w.tr.put(dailyPath1891, fmt.Sprintf("a longer day %d", w.hour), epoch.Add(time.Duration(w.hour)*time.Hour).Unix())
}

func (w *world1891) cycle(t *testing.T) CycleReport {
	t.Helper()
	w.svc.Now = fixedNow(epoch.Add(time.Duration(w.hour) * time.Hour))
	w.hour++
	return w.svc.RunCycle(context.Background())
}

func (w *world1891) record(t *testing.T) state.Record {
	t.Helper()
	rec, err := w.journal.Get(context.Background(), w.daily)
	if err != nil {
		t.Fatal(err)
	}
	return rec
}

func (w *world1891) reason(t *testing.T) string {
	t.Helper()
	detail, _, found, err := w.journal.LastEnteredDetail(context.Background(), w.daily, w.record(t).State)
	if err != nil || !found {
		t.Fatalf("LastEnteredDetail = found %v, %v", found, err)
	}
	return detail
}

func (w *world1891) wantState(t *testing.T, want lifecycle.State) {
	t.Helper()
	if got := lifecycle.State(w.record(t).State); got != want {
		t.Fatalf("state = %s, want %s", got, want)
	}
}

func onlyKeep1891(bs *config.BackupSet)    { bs.Include = []string{"keep*.dump"} }
func excludeLogs1891(bs *config.BackupSet) { bs.ExcludePaths = []string{"/logs/"} }

func TestAFlaggedRowClearsWhenTheSetNoLongerCollectsTheFile_1891(t *testing.T) {
	for _, way := range []struct {
		name   string
		narrow func(*config.BackupSet)
		gone   bool
		says   string
	}{
		{"include", onlyKeep1891, false, "include"},
		{"exclude_paths", excludeLogs1891, false, "exclude_paths"},
		{"gone from the source", nil, true, "no longer shows"},
		{"gone, and include narrowed too", onlyKeep1891, true, "no longer shows"},
		{"gone, beside an excluded folder with a longer name", func(bs *config.BackupSet) { bs.ExcludePaths = []string{"logs-old", "log"} }, true, "no longer shows"},
	} {
		for _, kind := range rowKinds1891 {
			t.Run(way.name+"/"+kind.name, func(t *testing.T) {
				w := newFlaggedWorld1891(t, kind)
				if w.record(t).DeletedByRetention {
					t.Fatal("a quarantined row reads as deleted by retention, so the clearing would skip it")
				}
				w.configure(t, way.narrow)
				if way.gone {
					delete(w.tr.objects, dailyPath1891)
				}
				report := w.cycle(t)

				w.wantState(t, kind.restored)
				if got := w.reason(t); !strings.Contains(got, way.says) || !strings.Contains(got, "daily.dump") {
					t.Fatalf("reason = %q, want it to name daily.dump and say %q", got, way.says)
				}
				if got := report.Sets[0].FailedArtifacts; got != 0 {
					t.Fatalf("the cycle that cleared the row still counts %d failed artifacts", got)
				}
				w.wantOnlyKeepCounts(t)

				for range 3 {
					if !way.gone {
						w.writeDaily()
					}
					w.cycle(t)
					w.wantState(t, kind.restored)
				}
				w.wantOnlyKeepCounts(t)
				if _, there := w.tr.objects[dailyPath1891]; there == way.gone {
					t.Fatalf("the file at the source is there = %v, want it left alone", there)
				}
			})
		}
	}
}

func (w *world1891) wantOnlyKeepCounts(t *testing.T) {
	t.Helper()
	ctx := context.Background()
	if !w.record(t).DeletedByRetention {
		t.Fatal("the cleared row is no longer marked as deleted by retention")
	}
	kept, err := w.svc.existingBackups(ctx, w.bs.ID)
	if err != nil || len(kept) != 1 || kept[0].Artifact.Name != "keep.dump" {
		t.Fatalf("existing backups = %v, %v, want keep.dump alone", kept, err)
	}
	preview, err := w.svc.RetentionPreview(ctx, w.bs.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(preview.Verdicts) != 1 || preview.Verdicts[0].Artifact.Name != "keep.dump" {
		t.Fatalf("retention verdicts = %+v, want keep.dump alone", preview.Verdicts)
	}
	report, err := w.svc.BuildHealthReport(ctx, VersionInfo{})
	if err != nil {
		t.Fatal(err)
	}
	if got := report.BackupSets[0].State; got != health.Healthy {
		t.Fatalf("the set reads %s (%s), want HEALTHY", got, report.BackupSets[0].Reason)
	}
}

func TestAFlaggedRowStaysWhileTheSetStillCollectsTheFile_1891(t *testing.T) {
	for _, kind := range rowKinds1891 {
		t.Run(kind.name, func(t *testing.T) {
			w := newFlaggedWorld1891(t, kind)
			w.configure(t, func(bs *config.BackupSet) {
				bs.Include = []string{"keep*.dump", "daily.*"}
				bs.ExcludePaths = []string{"log", "logs-old", "daily.dump"}
			})
			w.cycle(t)
			w.writeDaily()
			w.cycle(t)
			w.wantState(t, kind.flagged)
		})
	}
}

func TestAListingWithErrorsClearsNothingInANarrowedSet_1891(t *testing.T) {
	for name, narrow := range map[string]func(*config.BackupSet){"include": onlyKeep1891, "exclude_paths": excludeLogs1891} {
		for _, kind := range rowKinds1891 {
			t.Run(name+"/"+kind.name, func(t *testing.T) {
				w := newFlaggedWorld1891(t, kind)
				w.configure(t, narrow)
				w.tr.put("keep-2.dump", "one the source refuses to describe", epoch.Unix())
				w.tr.statRefused["keep-2.dump"] = true
				w.cycle(t)
				w.wantState(t, kind.flagged)

				w.tr.listErr = errors.New("the source cannot be listed")
				w.cycle(t)
				w.wantState(t, kind.flagged)
			})
		}
	}
}

func TestAnotherKindOfQuarantineStaysInANarrowedSet_1891(t *testing.T) {
	for name, narrow := range map[string]func(*config.BackupSet){"include": onlyKeep1891, "exclude_paths": excludeLogs1891} {
		for _, kind := range rowKinds1891 {
			t.Run(name+"/"+kind.name, func(t *testing.T) {
				w := newWorld1891(t, kind)
				mustWriteFile(t, w.record(t).LocalPath, "damaged on disk, and not the size it was")
				w.cycle(t)
				w.wantState(t, kind.flagged)
				w.configure(t, narrow)
				w.cycle(t)
				w.wantState(t, kind.flagged)
			})
		}
	}
}

func TestAClearedRowIsFlaggedAgainOnceTheSetCollectsTheFileAgain_1891(t *testing.T) {
	for _, kind := range rowKinds1891 {
		t.Run(kind.name, func(t *testing.T) {
			w := newFlaggedWorld1891(t, kind)
			collected := w.bs.Include
			w.configure(t, onlyKeep1891)
			w.cycle(t)
			w.wantState(t, kind.restored)
			w.configure(t, func(bs *config.BackupSet) { bs.Include = collected })
			w.cycle(t)
			w.wantState(t, kind.flagged)
		})
	}
}

func TestTheFlagNamesIncludeAsAWayOut_1891(t *testing.T) {
	w := newFlaggedWorld1891(t, rowKinds1891[0])
	if got := w.reason(t); !strings.Contains(got, "rename it at the source") || !strings.Contains(got, "leave it out of the set with include") {
		t.Fatalf("reason = %q, want it to name both the rename and include", got)
	}
}
