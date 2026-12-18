package retention

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/lifecycle"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/state"
)

// These tests pin "selection: additional" (#1699, D13 in
// docs/EPIC-W-incremental-by-default.md): the owner's "7 daily, 5 weekly,
// 12 monthly" read as 24 distinct fallbacks, one tier each, so that a
// backup can still be pulled up when some of the earlier ones are hacked or
// corrupted.
//
// The policy is written the way an operator writes it, as YAML, and goes
// through config.ValidateRetention like a real file does. That is also what
// keeps these tests compiling against a build that has never heard of the
// selection key: such a build drops it and decides with the overlapping
// union, and the assertions below say what that gets wrong.

// addChain7512 is the recommended chain, as tiers.
const addChain7512 = `
  - {name: daily, granularity: day, keep: 7}
  - {name: weekly, granularity: week, keep: 5}
  - {name: monthly, granularity: month, keep: 12}
`

// addPolicy decodes a retention block with selection: additional and the
// given tiers, then resolves it through config.ValidateRetention.
func addPolicy(t *testing.T, tiers string) config.Retention {
	t.Helper()
	src := "selection: additional\ntimezone: UTC\nweek_starts_on: monday\ntiers:" + tiers
	var r config.Retention
	if err := yaml.Unmarshal([]byte(src), &r); err != nil {
		t.Fatalf("decoding the retention block: %v\n%s", err, src)
	}
	if err := config.ValidateRetention(&r); err != nil {
		t.Fatalf("config.ValidateRetention: %v\n%s", err, src)
	}
	return r
}

// addDay is one civil date in UTC, the timezone every policy here uses.
func addDay(y int, m time.Month, d int) time.Time { return time.Date(y, m, d, 0, 0, 0, 0, time.UTC) }

// addName is the artifact name of the backup taken on day d.
func addName(d time.Time) string { return "d-" + d.Format("2006-01-02") }

// addDaily builds one valid backup a day at 02:00 from first to last
// inclusive, skipping any day in skip, with the state overridden for any day
// in states.
func addDaily(t *testing.T, set model.BackupSetID, first, last time.Time, skip map[string]bool, states map[string]lifecycle.State) []state.Record {
	t.Helper()
	var out []state.Record
	for d := first; !d.After(last); d = d.AddDate(0, 0, 1) {
		day := d.Format("2006-01-02")
		if skip[day] {
			continue
		}
		st := lifecycle.Complete
		if s, ok := states[day]; ok {
			st = s
		}
		at := d.Add(2 * time.Hour)
		out = append(out, state.Record{
			Artifact:     gfsMustArtifact(t, set, addName(d)),
			State:        string(st),
			DiscoveredAt: at,
			UpdatedAt:    at,
		})
	}
	return out
}

// addTiersByName is every verdict's tier names, keyed by artifact, for the
// kept ones only.
func addTiersByName(verdicts []GFSVerdict) map[string][]GFSTier {
	out := map[string][]GFSTier{}
	for _, v := range verdicts {
		if v.Keep {
			out[v.Artifact.Name] = v.tierNames()
		}
	}
	return out
}

// addAssertKept compares the kept set and each kept verdict's tiers with
// want, and reports every difference at once.
func addAssertKept(t *testing.T, verdicts []GFSVerdict, want map[string][]GFSTier) {
	t.Helper()
	got := addTiersByName(verdicts)
	var names []string
	for n := range got {
		names = append(names, n)
	}
	for n := range want {
		if _, ok := got[n]; !ok {
			names = append(names, n)
		}
	}
	sort.Strings(names)
	for _, n := range names {
		g, w := got[n], want[n]
		if !reflect.DeepEqual(g, w) {
			t.Errorf("%s: kept by %v, want %v", n, g, w)
		}
	}
}

// addGFSTiers is a verdict's tiers without FR-19's protected term.
func addGFSTiers(v GFSVerdict) []GFSTier {
	var out []GFSTier
	for _, s := range v.Tiers {
		if s.By == GFSSelectedByProtection {
			continue
		}
		out = append(out, s.Tier)
	}
	return out
}

func addDecide(t *testing.T, now time.Time, cfg config.Retention, set model.BackupSetID, records []state.Record) []GFSVerdict {
	t.Helper()
	verdicts, _, err := DecideKeep(now, cfg, set, records)
	if err != nil {
		t.Fatalf("DecideKeep: %v", err)
	}
	return verdicts
}

var (
	addToday = addDay(2026, 12, 17) // a Thursday
	addNow   = addToday.Add(12 * time.Hour)
	addLKG   = []GFSTier{GFSDaily, TierLastKnownGood}
)

// addNinetyDays is the worked example in the panel record: one backup a day
// from 2026-09-19 to 2026-12-17.
func addNinetyDays(t *testing.T, set model.BackupSetID, skip map[string]bool, states map[string]lifecycle.State) []state.Record {
	t.Helper()
	return addDaily(t, set, addDay(2026, 9, 19), addToday, skip, states)
}

// addNinetyDayWant is what the worked example keeps: seven dailies, the five
// Sundays before the daily slots, and the last day of each month the weekly
// slots did not reach.
func addNinetyDayWant() map[string][]GFSTier {
	return map[string][]GFSTier{
		"d-2026-12-17": addLKG,
		"d-2026-12-16": {GFSDaily},
		"d-2026-12-15": {GFSDaily},
		"d-2026-12-14": {GFSDaily},
		"d-2026-12-13": {GFSDaily},
		"d-2026-12-12": {GFSDaily},
		"d-2026-12-11": {GFSDaily},
		"d-2026-12-06": {GFSWeekly},
		"d-2026-11-29": {GFSWeekly},
		"d-2026-11-22": {GFSWeekly},
		"d-2026-11-15": {GFSWeekly},
		"d-2026-11-08": {GFSWeekly},
		"d-2026-11-30": {GFSMonthly},
		"d-2026-10-31": {GFSMonthly},
		"d-2026-09-30": {GFSMonthly},
	}
}

func TestAdditionalGolden90DaysKeepsSevenDailiesFiveSundaysThreeMonthEnds(t *testing.T) {
	set := gfsMustSet(t, "golden", "additional")
	records := addNinetyDays(t, set, nil, nil)
	verdicts := addDecide(t, addNow, addPolicy(t, addChain7512), set, records)

	if len(verdicts) != 90 {
		t.Fatalf("got %d verdicts, want one for each of the 90 backups", len(verdicts))
	}
	addAssertKept(t, verdicts, addNinetyDayWant())

	deletes := 0
	for _, v := range verdicts {
		if !v.Keep {
			deletes++
		}
	}
	if deletes != 75 {
		t.Errorf("%d delete candidates, want 75", deletes)
	}
}

func TestAdditionalFullHistoryKeepsExactly24AndEachHasOneTier(t *testing.T) {
	set := gfsMustSet(t, "golden", "full-history")
	records := addDaily(t, set, addToday.AddDate(0, 0, -499), addToday, nil, nil)
	verdicts := addDecide(t, addNow, addPolicy(t, addChain7512), set, records)

	perTier := map[GFSTier]int{}
	var oldest string
	kept := 0
	for _, v := range verdicts {
		if !v.Keep {
			continue
		}
		kept++
		tiers := addGFSTiers(v)
		if len(tiers) != 1 {
			t.Errorf("%s is kept by %v; every kept backup should belong to exactly one tier", v.Artifact.Name, v.Tiers)
			continue
		}
		perTier[tiers[0]]++
		if oldest == "" || v.Artifact.Name < oldest {
			oldest = v.Artifact.Name
		}
	}
	if kept != 24 {
		t.Errorf("kept %d backups, want exactly 24 (7 + 5 + 12)", kept)
	}
	if want := map[GFSTier]int{GFSDaily: 7, GFSWeekly: 5, GFSMonthly: 12}; !reflect.DeepEqual(perTier, want) {
		t.Errorf("per tier %v, want %v", perTier, want)
	}
	if oldest != "d-2025-12-31" {
		t.Errorf("oldest restore point %s, want d-2025-12-31 (the twelfth month end beyond the weekly slots)", oldest)
	}
}

func TestAdditionalRepresentativeIsNewestValidInWholeBucket(t *testing.T) {
	set := gfsMustSet(t, "golden", "whole-bucket")
	// No backup on Saturday 12-05 or Sunday 12-06, so the week of 11-30 is
	// represented by its newest valid backup, Friday 12-04.
	records := addNinetyDays(t, set, map[string]bool{"2026-12-05": true, "2026-12-06": true}, nil)
	verdicts := addDecide(t, addNow, addPolicy(t, addChain7512), set, records)

	want := addNinetyDayWant()
	delete(want, "d-2026-12-06")
	want["d-2026-12-04"] = []GFSTier{GFSWeekly}
	addAssertKept(t, verdicts, want)
}

func TestAdditionalQuarantinedNewestFallsBackInsideItsBucket(t *testing.T) {
	set := gfsMustSet(t, "golden", "quarantined")
	records := addNinetyDays(t, set, nil, map[string]lifecycle.State{
		"2026-12-17": lifecycle.Quarantined,
		"2026-12-06": lifecycle.Quarantined,
	})
	verdicts := addDecide(t, addNow, addPolicy(t, addChain7512), set, records)

	for _, v := range verdicts {
		if v.Artifact.Name == "d-2026-12-17" || v.Artifact.Name == "d-2026-12-06" {
			t.Errorf("a quarantined backup got a verdict: %+v", v)
		}
	}
	want := map[string][]GFSTier{
		"d-2026-12-16": addLKG,
		"d-2026-12-15": {GFSDaily},
		"d-2026-12-14": {GFSDaily},
		"d-2026-12-13": {GFSDaily},
		"d-2026-12-12": {GFSDaily},
		"d-2026-12-11": {GFSDaily},
		"d-2026-12-10": {GFSDaily},
		"d-2026-12-05": {GFSWeekly},
		"d-2026-11-29": {GFSWeekly},
		"d-2026-11-22": {GFSWeekly},
		"d-2026-11-15": {GFSWeekly},
		"d-2026-11-08": {GFSWeekly},
		"d-2026-11-30": {GFSMonthly},
		"d-2026-10-31": {GFSMonthly},
		"d-2026-09-30": {GFSMonthly},
	}
	addAssertKept(t, verdicts, want)
}

func TestAdditionalInvalidBackupNeverUsesASlot(t *testing.T) {
	set := gfsMustSet(t, "golden", "invalid")
	records := addDaily(t, set, addDay(2026, 12, 11), addToday, nil, map[string]lifecycle.State{
		"2026-12-17": lifecycle.Failed,
		"2026-12-16": lifecycle.Quarantined,
		"2026-12-14": lifecycle.QuarantinedLost,
		"2026-12-13": lifecycle.Committed,
		"2026-12-12": lifecycle.RemoteRetained,
	})
	verdicts := addDecide(t, addNow, addPolicy(t, "\n  - {name: daily, granularity: day, keep: 3}\n"), set, records)

	addAssertKept(t, verdicts, map[string][]GFSTier{
		"d-2026-12-15": addLKG,
		"d-2026-12-13": {GFSDaily},
		"d-2026-12-12": {GFSDaily},
	})
	if got := len(verdicts); got != 4 {
		t.Errorf("%d verdicts, want 4: the three invalid backups get none, and d-2026-12-11 is the one delete candidate", got)
	}
}

func TestAdditionalEmptyBucketReachesFurtherBack(t *testing.T) {
	set := gfsMustSet(t, "golden", "empty-week")
	skip := map[string]bool{}
	for d := addDay(2026, 11, 16); !d.After(addDay(2026, 11, 22)); d = d.AddDate(0, 0, 1) {
		skip[d.Format("2006-01-02")] = true
	}
	records := addNinetyDays(t, set, skip, nil)
	verdicts := addDecide(t, addNow, addPolicy(t, addChain7512), set, records)

	want := addNinetyDayWant()
	delete(want, "d-2026-11-22")
	want["d-2026-11-01"] = []GFSTier{GFSWeekly}
	addAssertKept(t, verdicts, want)
}

func TestAdditionalSameDayRunsKeepOnlyTheNewestValid(t *testing.T) {
	set := gfsMustSet(t, "golden", "same-day")
	records := addNinetyDays(t, set, nil, nil)
	late := addToday.Add(13 * time.Hour)
	later := addToday.Add(20 * time.Hour)
	records = append(records,
		state.Record{Artifact: gfsMustArtifact(t, set, "late-2026-12-17"), State: string(lifecycle.Complete), DiscoveredAt: late, UpdatedAt: late},
		state.Record{Artifact: gfsMustArtifact(t, set, "quarantined-2026-12-17"), State: string(lifecycle.Quarantined), DiscoveredAt: later, UpdatedAt: later},
	)
	verdicts := addDecide(t, addToday.Add(23*time.Hour), addPolicy(t, addChain7512), set, records)

	want := addNinetyDayWant()
	delete(want, "d-2026-12-17")
	want["late-2026-12-17"] = addLKG
	addAssertKept(t, verdicts, want)
}

// addSparseHistory is an irregular history: gaps, several runs on one day,
// and invalid states mixed in, from a fixed pseudo-random sequence so every
// run of the test sees the same one.
func addSparseHistory(t *testing.T, set model.BackupSetID) []state.Record {
	t.Helper()
	var out []state.Record
	x := uint32(1699)
	next := func() uint32 { x = x*1664525 + 1013904223; return x >> 8 }
	d := addDay(2025, 1, 3)
	for i := 0; i < 260; i++ {
		d = d.AddDate(0, 0, int(next()%4)) // 0 means another run the same day
		at := d.Add(time.Duration(next()%86400) * time.Second)
		st := lifecycle.Complete
		switch next() % 9 {
		case 0:
			st = lifecycle.Failed
		case 1:
			st = lifecycle.Quarantined
		case 2:
			st = lifecycle.Committed
		}
		out = append(out, state.Record{
			Artifact:     gfsMustArtifact(t, set, fmt.Sprintf("s-%03d", i)),
			State:        string(st),
			DiscoveredAt: at,
			UpdatedAt:    at,
		})
	}
	return out
}

func addNewest(records []state.Record) time.Time {
	var newest time.Time
	for _, r := range records {
		if r.DiscoveredAt.After(newest) {
			newest = r.DiscoveredAt
		}
	}
	return newest
}

func TestAdditionalVerdictsDoNotDependOnNow(t *testing.T) {
	cfg := addPolicy(t, addChain7512)
	for _, tc := range []struct {
		name    string
		records func(*testing.T, model.BackupSetID) []state.Record
	}{
		{"ninety days", func(t *testing.T, set model.BackupSetID) []state.Record { return addNinetyDays(t, set, nil, nil) }},
		{"sparse", addSparseHistory},
	} {
		t.Run(tc.name, func(t *testing.T) {
			set := gfsMustSet(t, "golden", "clock")
			records := tc.records(t, set)
			base := addNewest(records)
			first := addDecide(t, base, cfg, set, records)
			for _, later := range []time.Duration{time.Hour, 24 * time.Hour, 9 * 24 * time.Hour, 45 * 24 * time.Hour, 400 * 24 * time.Hour, 4000 * 24 * time.Hour} {
				got := addDecide(t, base.Add(later), cfg, set, records)
				if !reflect.DeepEqual(got, first) {
					t.Errorf("deciding %v later changed the verdicts:\nfirst: %v\nlater: %v", later, addTiersByName(first), addTiersByName(got))
				}
			}
		})
	}
}

func TestAdditionalNeverNeedsABackupItReleased(t *testing.T) {
	cfg := addPolicy(t, addChain7512)
	set := gfsMustSet(t, "golden", "walk")
	history := addDaily(t, set, addToday.AddDate(0, 0, -499), addToday, nil, nil)

	var survivors []state.Record
	for i, rec := range history {
		now := rec.DiscoveredAt.Add(10 * time.Hour)
		survivors = append(survivors, rec)

		walked := addDecide(t, now, cfg, set, survivors)
		full := addDecide(t, now, cfg, set, history[:i+1])
		if w, f := addTiersByName(walked), addTiersByName(full); !reflect.DeepEqual(w, f) {
			t.Fatalf("day %d (%s): deciding over what survived keeps %v, deciding over the whole history keeps %v; a released backup was needed again",
				i, rec.Artifact.Name, w, f)
		}

		keep := map[string]bool{}
		for _, v := range walked {
			if v.Keep {
				keep[v.Artifact.Name] = true
			}
		}
		next := survivors[:0]
		for _, s := range survivors {
			if keep[s.Artifact.Name] {
				next = append(next, s)
			}
		}
		survivors = next
	}
	if len(survivors) != 24 {
		t.Errorf("after 500 days %d backups survive, want exactly 24", len(survivors))
	}
}

func TestAdditionalStalledSetKeepsEverySlot(t *testing.T) {
	cfg := addPolicy(t, addChain7512)
	set := gfsMustSet(t, "golden", "stalled")
	// The source stops on 11-27.
	records := addDaily(t, set, addDay(2025, 6, 1), addDay(2026, 11, 27), nil, nil)

	atStop := addDecide(t, addDay(2026, 11, 27).Add(12*time.Hour), cfg, set, records)
	weeksLater := addDecide(t, addNow, cfg, set, records)
	if !reflect.DeepEqual(weeksLater, atStop) {
		t.Errorf("three weeks without a backup changed the verdicts:\nat the stop: %v\nthree weeks later: %v", addTiersByName(atStop), addTiersByName(weeksLater))
	}
	if got := len(addTiersByName(weeksLater)); got != 24 {
		t.Errorf("a stalled set keeps %d backups, want all 24 slots", got)
	}
}

func TestAdditionalProducerPassOnlyAddsKeeps(t *testing.T) {
	cfg := addPolicy(t, addChain7512)
	set := gfsMustSet(t, "golden", "backlog")
	// A year of dumps ingested in one cycle: one discovery instant, and the
	// producer's own date on each.
	ingest := addNow.Add(-time.Hour)
	var withProducer, discoveryOnly []state.Record
	for d := addToday.AddDate(0, 0, -399); !d.After(addToday); d = d.AddDate(0, 0, 1) {
		mod := d.Add(time.Hour)
		rec := state.Record{Artifact: gfsMustArtifact(t, set, addName(d)), State: string(lifecycle.Complete), DiscoveredAt: ingest, UpdatedAt: ingest}
		discoveryOnly = append(discoveryOnly, rec)
		rec.Remote.ModTime = &mod
		withProducer = append(withProducer, rec)
	}

	full := addTiersByName(addDecide(t, addNow, cfg, set, withProducer))
	bare := addTiersByName(addDecide(t, addNow, cfg, set, discoveryOnly))
	for name := range bare {
		if _, ok := full[name]; !ok {
			t.Errorf("%s is kept without the producer timestamps and not with them; the producer pass may only add keeps", name)
		}
	}

	verdicts, err := GFSDecide(addNow, cfg, set, withProducer)
	if err != nil {
		t.Fatalf("GFSDecide: %v", err)
	}
	byProducer := 0
	for _, v := range verdicts {
		for _, s := range v.Tiers {
			if s.By == GFSSelectedByProducer || s.By == GFSSelectedByBoth {
				byProducer++
				break
			}
		}
	}
	if byProducer != 24 {
		t.Errorf("the producer pass selected %d backups, want 24: a year of daily producer dates fills every slot", byProducer)
	}
}

func TestHomeMediumUnderAdditionalIsTheOneSelectingTier(t *testing.T) {
	cfg := addPolicy(t, `
  - {name: daily, granularity: day, keep: 7}
  - {name: weekly, granularity: week, keep: 5, medium: warm}
  - {name: monthly, granularity: month, keep: 12, medium: cold}
`)
	chain := cfg.EffectiveTiers()
	set := gfsMustSet(t, "golden", "home")
	verdicts := addDecide(t, addNow, cfg, set, addNinetyDays(t, set, nil, nil))

	mediumOf := map[GFSTier]string{GFSDaily: config.MediumLocal, GFSWeekly: "warm", GFSMonthly: "cold"}
	homes := map[string]string{}
	for _, v := range verdicts {
		if !v.Keep {
			continue
		}
		tiers := addGFSTiers(v)
		if len(tiers) != 1 {
			t.Errorf("%s is kept by %v, want exactly one tier", v.Artifact.Name, v.Tiers)
			continue
		}
		home, ok, err := HomeMedium(chain, v)
		if err != nil || !ok {
			t.Fatalf("HomeMedium(%s) = %q, %v, %v", v.Artifact.Name, home, ok, err)
		}
		homes[v.Artifact.Name] = home
		if home != mediumOf[tiers[0]] {
			t.Errorf("%s: home %q, want %q, the medium of the one tier that selected it", v.Artifact.Name, home, mediumOf[tiers[0]])
		}
		for _, other := range []string{"warm", "cold"} {
			if other == home {
				continue
			}
			if sel, why, err := TierMediumSelects(chain, v, other); err != nil || sel {
				t.Errorf("%s: a copy on %q is still wanted (%s, %v); under additional only its own tier's medium is", v.Artifact.Name, other, why, err)
			}
		}
	}
	for name, want := range map[string]string{"d-2026-12-17": config.MediumLocal, "d-2026-11-08": "warm", "d-2026-11-30": "cold"} {
		if homes[name] != want {
			t.Errorf("%s: home %q, want %q", name, homes[name], want)
		}
	}
}

func TestAdditionalFutureDatedBackupIsNotSelected(t *testing.T) {
	set := gfsMustSet(t, "golden", "future")
	records := addNinetyDays(t, set, nil, nil)
	ahead := addDay(2026, 12, 20).Add(2 * time.Hour)
	records = append(records, state.Record{Artifact: gfsMustArtifact(t, set, "ahead-2026-12-20"), State: string(lifecycle.Complete), DiscoveredAt: ahead, UpdatedAt: ahead})
	verdicts := addDecide(t, addNow, addPolicy(t, addChain7512), set, records)

	// Today's behaviour, pinned: a backup dated after now is never a tier's
	// representative. It is the newest valid backup, so FR-19 still protects
	// it, and the daily slots start at today.
	want := addNinetyDayWant()
	want["d-2026-12-17"] = []GFSTier{GFSDaily}
	want["ahead-2026-12-20"] = []GFSTier{TierLastKnownGood}
	addAssertKept(t, verdicts, want)
}

// addPruneFixture is three daily backups with real files under a temporary
// root and a policy of two daily slots, so the oldest is a delete candidate
// whose slot went to d-2026-12-16.
func addPruneFixture(t *testing.T) (config.BackupSet, config.Retention, []state.Record) {
	t.Helper()
	root := t.TempDir()
	set := gfsMustSet(t, "golden", "prune")
	bs := pruneBackupSet(set, root)
	var records []state.Record
	for _, d := range []time.Time{addDay(2026, 12, 15), addDay(2026, 12, 16), addToday} {
		a := gfsMustArtifact(t, set, addName(d))
		path := filepath.Join(root, a.Name)
		pruneWriteFile(t, path, a.Name)
		records = append(records, pruneRecord(a, lifecycle.Complete, d.Add(2*time.Hour), path))
	}
	return bs, addPolicy(t, "\n  - {name: daily, granularity: day, keep: 2}\n"), records
}

func TestAdditionalDeleteNamesTheBackupThatTookItsSlot(t *testing.T) {
	bs, cfg, records := addPruneFixture(t)
	verdicts, err := PruneDecide(addNow, cfg, bs, records, AllLocal)
	if err != nil {
		t.Fatalf("PruneDecide: %v", err)
	}
	v := pruneFindVerdict(t, verdicts, "d-2026-12-15")
	if v.Action != PruneDelete {
		t.Fatalf("d-2026-12-15: %s (%s), want DELETE", v.Action, v.Reason)
	}
	if !strings.Contains(v.Reason, "d-2026-12-16") {
		t.Errorf("the delete reason does not name the backup that took its slot (d-2026-12-16): %s", v.Reason)
	}
}

func TestAdditionalDeleteIsRefusedWhenTheBackupThatTookItsSlotIsGone(t *testing.T) {
	bs, cfg, records := addPruneFixture(t)
	if err := os.Remove(filepath.Join(bs.LocalPath, "d-2026-12-16")); err != nil {
		t.Fatalf("removing the successor's copy: %v", err)
	}
	verdicts, err := PruneApplyWithCurrent(t.Context(), addNow, cfg, bs, records, AllLocal, nil, addCurrent(records, AllLocal))
	if err != nil {
		t.Fatalf("PruneApply: %v", err)
	}
	v := pruneFindVerdict(t, verdicts, "d-2026-12-15")
	if v.Action != PruneRefuse {
		t.Errorf("d-2026-12-15: %s (%s), want REFUSE: the backup that took its slot has no copy any more", v.Action, v.Reason)
	}
	if !strings.Contains(v.Reason, "d-2026-12-16") {
		t.Errorf("the refusal does not name the backup that took the slot: %s", v.Reason)
	}
	pruneMustExist(t, filepath.Join(bs.LocalPath, "d-2026-12-15"))
}

func TestAdditionalUnknownSelectionIsRefusedByTheEngine(t *testing.T) {
	// A caller that skipped config.Validate must not get a fallback.
	var cfg config.Retention
	if err := yaml.Unmarshal([]byte("selection: bogus\ntimezone: UTC\nweek_starts_on: monday\ntiers:"+addChain7512), &cfg); err != nil {
		t.Fatalf("decoding: %v", err)
	}
	set := gfsMustSet(t, "golden", "bogus")
	if _, err := GFSDecide(addNow, cfg, set, addNinetyDays(t, set, nil, nil)); err == nil || !strings.Contains(err.Error(), "bogus") {
		t.Errorf("GFSDecide with selection %q: err = %v, want a refusal naming it", "bogus", err)
	}
}

func TestOverlappingSelectionDecidesExactlyLikeAnAbsentOne(t *testing.T) {
	var absent, explicit config.Retention
	if err := config.ValidateRetention(&absent); err != nil {
		t.Fatalf("ValidateRetention: %v", err)
	}
	if err := yaml.Unmarshal([]byte("selection: overlapping\n"), &explicit); err != nil {
		t.Fatalf("decoding: %v", err)
	}
	if err := config.ValidateRetention(&explicit); err != nil {
		t.Fatalf("ValidateRetention: %v", err)
	}
	set := gfsMustSet(t, "golden", "baseline")
	now := time.Date(2026, 8, 29, 12, 0, 0, 0, time.UTC)
	records := goldenRecords(t, set)
	a := addDecide(t, now, absent, set, records)
	e := addDecide(t, now, explicit, set, records)
	if !reflect.DeepEqual(a, e) {
		t.Errorf("selection: overlapping decides differently from an absent selection:\nabsent:   %+v\nexplicit: %+v", a, e)
	}
}

// TestAdditionalDeleteIsRefusedWhenAContestedSuccessorHasNoLocalCopy: the
// backup that took the slot is mid-move (two ACTIVE placements) and its
// local file is gone. More placements are not a confirmed copy of it, so
// the older backup stays and the refusal names the one that took its slot.
func TestAdditionalDeleteIsRefusedWhenAContestedSuccessorHasNoLocalCopy(t *testing.T) {
	bs, cfg, records := addPruneFixture(t)
	if err := os.Remove(filepath.Join(bs.LocalPath, "d-2026-12-16")); err != nil {
		t.Fatalf("removing the successor's copy: %v", err)
	}
	contested := func(id model.ArtifactID) Location {
		if id.Name == "d-2026-12-16" {
			return Location{Status: LocationContested}
		}
		return AllLocal(id)
	}
	verdicts, err := PruneApplyWithCurrent(t.Context(), addNow, cfg, bs, records, contested, nil, addCurrent(records, contested))
	if err != nil {
		t.Fatalf("PruneApply: %v", err)
	}
	v := pruneFindVerdict(t, verdicts, "d-2026-12-15")
	if v.Action != PruneRefuse {
		t.Errorf("d-2026-12-15: %s (%s), want REFUSE: the backup that took its slot is contested and has no local copy", v.Action, v.Reason)
	}
	if !strings.Contains(v.Reason, "d-2026-12-16") {
		t.Errorf("the refusal does not name the backup that took the slot: %s", v.Reason)
	}
	pruneMustExist(t, filepath.Join(bs.LocalPath, "d-2026-12-15"))
}

// TestAdditionalDeleteGoesAheadWhenAContestedSuccessorStillHasItsLocalCopy
// is the other half: a successor mid-move whose local file is still a
// real, regular file is a confirmed copy, so the delete is not held.
func TestAdditionalDeleteGoesAheadWhenAContestedSuccessorStillHasItsLocalCopy(t *testing.T) {
	bs, cfg, records := addPruneFixture(t)
	contested := func(id model.ArtifactID) Location {
		if id.Name == "d-2026-12-16" {
			return Location{Status: LocationContested}
		}
		return AllLocal(id)
	}
	verdicts, err := PruneApplyWithCurrent(t.Context(), addNow, cfg, bs, records, contested, nil, addCurrent(records, contested))
	if err != nil {
		t.Fatalf("PruneApply: %v", err)
	}
	if v := pruneFindVerdict(t, verdicts, "d-2026-12-15"); v.Action != PruneDelete {
		t.Errorf("d-2026-12-15: %s (%s), want DELETE: the backup that took its slot still has its local copy", v.Action, v.Reason)
	}
}

// addCurrent answers PruneApply's CurrentRecord from records and where, the
// way the journal would if nothing had changed since they were read.
func addCurrent(records []state.Record, where ArtifactLocator) CurrentRecord {
	return func(_ context.Context, id model.ArtifactID) (state.Record, Location, error) {
		for _, rec := range records {
			if rec.Artifact == id {
				return rec, where(id), nil
			}
		}
		return state.Record{}, Location{}, fmt.Errorf("no journal row for %s", id)
	}
}

// TestAdditionalDeleteIsRefusedWhenTheSlotHolderChangedSinceThePlan is the
// unit half of internal/app's
// TestPruneApplySnapshotRereadsTheSlotHolderUnderAdditional: records still
// say COMPLETE, the current row says QUARANTINED_LOST, and the current row
// is the one the delete is checked against.
func TestAdditionalDeleteIsRefusedWhenTheSlotHolderChangedSinceThePlan(t *testing.T) {
	bs, cfg, records := addPruneFixture(t)
	reviewed := addCurrent(records, AllLocal)
	current := func(ctx context.Context, id model.ArtifactID) (state.Record, Location, error) {
		rec, loc, err := reviewed(ctx, id)
		if id.Name == "d-2026-12-16" {
			rec.State = string(lifecycle.QuarantinedLost)
		}
		return rec, loc, err
	}
	verdicts, err := PruneApplyWithCurrent(t.Context(), addNow, cfg, bs, records, AllLocal, nil, current)
	if err != nil {
		t.Fatalf("PruneApply: %v", err)
	}
	v := pruneFindVerdict(t, verdicts, "d-2026-12-15")
	if v.Action != PruneRefuse || !strings.Contains(v.Reason, "d-2026-12-16") || !strings.Contains(v.Reason, string(lifecycle.QuarantinedLost)) {
		t.Errorf("d-2026-12-15: %s (%s), want a REFUSE naming d-2026-12-16 and its current state", v.Action, v.Reason)
	}
	pruneMustExist(t, filepath.Join(bs.LocalPath, "d-2026-12-15"))
}

// TestAdditionalDeleteIsRefusedWhenTheSlotHolderCannotBeReRead covers the
// two ways the fresh read can fail to answer: no CurrentRecord at all, and
// a read that errors. Either way the delete it would justify is refused.
func TestAdditionalDeleteIsRefusedWhenTheSlotHolderCannotBeReRead(t *testing.T) {
	failing := func(context.Context, model.ArtifactID) (state.Record, Location, error) {
		return state.Record{}, Location{}, errors.New("journal closed")
	}
	for name, current := range map[string]CurrentRecord{"nil": nil, "an error": failing} {
		t.Run(name, func(t *testing.T) {
			bs, cfg, records := addPruneFixture(t)
			verdicts, err := PruneApplyWithCurrent(t.Context(), addNow, cfg, bs, records, AllLocal, nil, current)
			if err != nil {
				t.Fatalf("PruneApply: %v", err)
			}
			v := pruneFindVerdict(t, verdicts, "d-2026-12-15")
			if v.Action != PruneRefuse || !strings.Contains(v.Reason, "d-2026-12-16") {
				t.Errorf("d-2026-12-15: %s (%s), want a REFUSE naming d-2026-12-16", v.Action, v.Reason)
			}
			pruneMustExist(t, filepath.Join(bs.LocalPath, "d-2026-12-15"))
		})
	}
}

// TestAdditionalSlotHolderOnAMediumIsConfirmedByItsCurrentPlacement: a slot
// holder confirmed on a medium counts as good on its one ACTIVE placement
// row, the evidence pruneLastKnownGoodUnconfirmed accepts for a restore
// point on a medium, and since the row is read fresh, a placement that is
// gone by the time of the delete leaves it needing a local copy it does
// not have.
func TestAdditionalSlotHolderOnAMediumIsConfirmedByItsCurrentPlacement(t *testing.T) {
	onCold := func(id model.ArtifactID) Location {
		if id.Name == "d-2026-12-16" {
			return Location{Medium: "cold", Status: LocationConfirmed}
		}
		return AllLocal(id)
	}
	unrecorded := func(id model.ArtifactID) Location {
		if id.Name == "d-2026-12-16" {
			return Location{Status: LocationUnrecorded}
		}
		return AllLocal(id)
	}
	cases := []struct {
		name string
		now  ArtifactLocator
		want PruneAction
	}{
		{"its placement is still active", onCold, PruneDelete},
		{"its placement is gone since the plan", unrecorded, PruneRefuse},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			bs, cfg, records := addPruneFixture(t)
			if err := os.Remove(filepath.Join(bs.LocalPath, "d-2026-12-16")); err != nil {
				t.Fatalf("removing the successor's local copy: %v", err)
			}
			verdicts, err := PruneApplyWithCurrent(t.Context(), addNow, cfg, bs, records, onCold, nil, addCurrent(records, c.now))
			if err != nil {
				t.Fatalf("PruneApply: %v", err)
			}
			if v := pruneFindVerdict(t, verdicts, "d-2026-12-15"); v.Action != c.want {
				t.Errorf("d-2026-12-15: %s (%s), want %s", v.Action, v.Reason, c.want)
			}
		})
	}
}

// TestOverlappingApplyNeverReadsASlotHolder: without selection: additional
// nothing takes a slot, so PruneApply never makes the fresh read, and a
// delete goes ahead exactly as it did before the read existed.
func TestOverlappingApplyNeverReadsASlotHolder(t *testing.T) {
	bs, _, records := addPruneFixture(t)
	never := func(_ context.Context, id model.ArtifactID) (state.Record, Location, error) {
		t.Errorf("an overlapping policy read the journal row of %s as a slot holder", id)
		return state.Record{}, Location{}, errors.New("unexpected")
	}
	verdicts, err := PruneApplyWithCurrent(t.Context(), addNow, pruneTodayOnlyChain(), bs, records, AllLocal, nil, never)
	if err != nil {
		t.Fatalf("PruneApply: %v", err)
	}
	if v := pruneFindVerdict(t, verdicts, "d-2026-12-15"); v.Action != PruneDelete {
		t.Errorf("d-2026-12-15: %s (%s), want DELETE under the overlapping union", v.Action, v.Reason)
	}
}
