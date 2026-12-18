package retention

import (
	"fmt"
	"sort"
	"time"

	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/state"
)

// This file is retention.selection: additional (#1699, D13 in
// docs/EPIC-W-incremental-by-default.md), the second resolver beside the
// overlapping union in gfs.go.
//
// The owner's "7 daily, 5 weekly, 12 monthly" is a list of independent
// fallbacks: seven days, then the last day of each of five more weeks, then
// the last day of each of twelve more months, so a backup can still be
// pulled up when some of the earlier ones are hacked or corrupted. The
// overlapping union cannot say that, because one recent backup is the
// daily, the weekly and the monthly representative at once. So here:
//
//  1. The tiers are walked in chain order, which config.Validate holds to
//     fine before coarse.
//  2. In each tier, a bucket's representative is the newest valid backup in
//     the whole calendar bucket (a day, a week from the configured week
//     start, a month, in the policy's timezone). Valid is what it is for
//     the union: the managed-complete states, filtered before any of this.
//  3. The buckets are walked newest first. One whose representative a finer
//     tier already holds is skipped, and so is one with no valid backup;
//     neither uses a slot. The tier stops when it holds keep of them.
//
// Nothing here reads the clock except to leave out a backup dated after
// today, which the union never selects either. So a set that stops backing
// up keeps every slot it had, and a backup loses its slot only to a newer
// valid one. TestAdditionalVerdictsDoNotDependOnNow and
// TestAdditionalNeverNeedsABackupItReleased hold both.
//
// Each placement (discovery, and the producer's own timestamp where it is
// admissible; see bucketkey.go) runs the rule on its own and the two are
// unioned, for the reason the union gives: an untrusted producer timestamp
// may add a keep and never take one away.

// gfsAdditionalCandidate is one backup competing for a bucket.
type gfsAdditionalCandidate struct {
	artifact model.ArtifactID
	occurred time.Time
}

// gfsAdditionalPass is one placement's run of the rule.
type gfsAdditionalPass struct {
	// tierOf is the index of the tier whose slot holds an artifact.
	tierOf map[model.ArtifactID]int

	// reps is each tier's representative per bucket, over every valid
	// backup this placement could date, counted or not.
	reps []map[gfsCivilDate]gfsAdditionalCandidate

	// lastSlot is the artifact in each tier's last slot, set only when the
	// tier used all of them.
	lastSlot []*model.ArtifactID

	// ties is issue #292's per-tier map: a backup that placed at the exact
	// instant of a counted bucket's representative and lost only the name
	// tie-break, mapped to that representative.
	ties []map[model.ArtifactID]model.ArtifactID

	// dates is the civil date each artifact was placed on, for the
	// successor walk.
	dates map[model.ArtifactID]gfsCivilDate

	// held is each tier's slots in the order they were filled, newest
	// bucket first, with the bucket each one stands for. GFSSlots reports
	// it; nothing decides from it.
	held [][]gfsAdditionalHeld
}

// gfsAdditionalHeld is one filled slot: the backup and its bucket.
type gfsAdditionalHeld struct {
	artifact model.ArtifactID
	bucket   gfsCivilDate
	date     gfsCivilDate
}

// gfsDecideAdditional fills verdicts under selection: additional. eligible
// and verdicts are GFSDecide's own, already filtered to valid backups of
// this set.
func gfsDecideAdditional(chain []config.RetentionTier, today gfsCivilDate, weekStartDay time.Weekday, eligible []gfsDated, verdicts map[model.ArtifactID]*GFSVerdict) ([]GFSVerdict, error) {
	for i, t := range chain {
		// config.Validate refuses this; a caller that skipped it gets the
		// same answer rather than a window quietly ignored.
		if t.WindowUnit != "" {
			return nil, fmt.Errorf("retention: tiers[%d]: window_unit %q has no meaning under selection %q, where keep is a number of backups", i, t.WindowUnit, config.RetentionSelectionAdditional)
		}
	}
	tiers, err := gfsResolveChain(chain, today, weekStartDay)
	if err != nil {
		return nil, err
	}

	byDiscovery := gfsCountSlots(chain, tiers, today, eligible, gfsDiscoveryPlacement)
	byProducer := gfsCountSlots(chain, tiers, today, eligible, gfsProducerPlacement)

	for ti, tb := range tiers {
		// The same attribution walk as the union's, over eligible so the
		// order never depends on a map: within one placement a backup holds
		// at most one slot, so a verdict names a tier at most once.
		for _, d := range eligible {
			inDiscovery := gfsHoldsSlot(byDiscovery, d.artifact, ti)
			inProducer := gfsHoldsSlot(byProducer, d.artifact, ti)
			if !inDiscovery && !inProducer {
				continue
			}
			by := GFSSelectedByBoth
			switch {
			case !inProducer:
				by = GFSSelectedByDiscovery
			case !inDiscovery:
				by = GFSSelectedByProducer
			}
			v := verdicts[d.artifact]
			v.Keep = true
			v.Tiers = append(v.Tiers, GFSTierSelection{Tier: tb.tier, By: by})
		}
		// Producer ties only, for the reason GFSDecide gives.
		for loser, sibling := range byProducer.ties[ti] {
			v := verdicts[loser]
			v.SiblingCollisions = append(v.SiblingCollisions, GFSSiblingCollision{Tier: tb.tier, By: GFSSelectedByProducer, Sibling: sibling})
		}
	}

	for _, d := range eligible {
		v := verdicts[d.artifact]
		if v.Keep {
			continue
		}
		if s, ok := byDiscovery.successor(chain, tiers, d.artifact); ok {
			v.DisplacedBy = &s
		}
	}

	return gfsFinish(verdicts), nil
}

func gfsHoldsSlot(p gfsAdditionalPass, a model.ArtifactID, tier int) bool {
	ti, ok := p.tierOf[a]
	return ok && ti == tier
}

// gfsCountSlots runs the rule once, over one placement.
func gfsCountSlots(chain []config.RetentionTier, tiers []gfsBoundTier, today gfsCivilDate, eligible []gfsDated, place func(gfsDated) (gfsPlacement, bool)) gfsAdditionalPass {
	p := gfsAdditionalPass{
		tierOf:   map[model.ArtifactID]int{},
		reps:     make([]map[gfsCivilDate]gfsAdditionalCandidate, len(tiers)),
		lastSlot: make([]*model.ArtifactID, len(tiers)),
		ties:     make([]map[model.ArtifactID]model.ArtifactID, len(tiers)),
		dates:    map[model.ArtifactID]gfsCivilDate{},
		held:     make([][]gfsAdditionalHeld, len(tiers)),
	}

	type placed struct {
		gfsAdditionalCandidate
		date gfsCivilDate
	}
	var cands []placed
	for _, d := range eligible {
		pl, ok := place(d)
		// A backup dated after today is never a representative, exactly
		// as under the union (TestAdditionalFutureDatedBackupIsNotSelected).
		if !ok || pl.date.after(today) {
			continue
		}
		cands = append(cands, placed{gfsAdditionalCandidate{artifact: d.artifact, occurred: pl.occurred}, pl.date})
		p.dates[d.artifact] = pl.date
	}

	for ti, tb := range tiers {
		members := map[gfsCivilDate][]gfsAdditionalCandidate{}
		reps := map[gfsCivilDate]gfsAdditionalCandidate{}
		for _, c := range cands {
			key := tb.bucket(c.date)
			members[key] = append(members[key], c.gfsAdditionalCandidate)
			if cur, ok := reps[key]; !ok || gfsIsNewerRepresentative(c.artifact, c.occurred, cur.artifact, cur.occurred) {
				reps[key] = c.gfsAdditionalCandidate
			}
		}
		p.reps[ti] = reps
		p.ties[ti] = map[model.ArtifactID]model.ArtifactID{}

		keep := chain[ti].Keep
		if keep <= 0 {
			continue
		}
		keys := make([]gfsCivilDate, 0, len(reps))
		for k := range reps {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool { return keys[j].before(keys[i]) })

		used := 0
		for _, k := range keys {
			if used == keep {
				break
			}
			rep := reps[k]
			if _, held := p.tierOf[rep.artifact]; !held {
				p.tierOf[rep.artifact] = ti
				p.held[ti] = append(p.held[ti], gfsAdditionalHeld{artifact: rep.artifact, bucket: k, date: p.dates[rep.artifact]})
				used++
				if used == keep {
					a := rep.artifact
					p.lastSlot[ti] = &a
				}
			}
			for _, c := range members[k] {
				if c.artifact != rep.artifact && c.occurred.Equal(rep.occurred) {
					p.ties[ti][c.artifact] = rep.artifact
				}
			}
		}
	}
	return p
}

// successor names the backup that took a released backup's slot, which is
// what Pruner and PruneApply re-check before deleting it.
//
// Fine to coarse, the first bucket of x's whose representative is some
// other backup holding a slot: that backup is the reason x is not the one
// kept there, and if it goes bad, x may be needed again. When x is its own
// representative everywhere, it fell off the end of the chain, and the
// backup in the coarsest tier's last slot is the one whose slot x would
// have had. A backup dated after today has none.
func (p gfsAdditionalPass) successor(chain []config.RetentionTier, tiers []gfsBoundTier, x model.ArtifactID) (model.ArtifactID, bool) {
	date, ok := p.dates[x]
	if !ok {
		return model.ArtifactID{}, false
	}
	coarsest := -1
	for ti, tb := range tiers {
		if chain[ti].Keep <= 0 {
			continue
		}
		coarsest = ti
		rep, ok := p.reps[ti][tb.bucket(date)]
		if !ok || rep.artifact == x {
			continue
		}
		if _, held := p.tierOf[rep.artifact]; held {
			return rep.artifact, true
		}
	}
	if coarsest >= 0 && p.lastSlot[coarsest] != nil {
		return *p.lastSlot[coarsest], true
	}
	return model.ArtifactID{}, false
}

// GFSTierSlots is one tier's slots under selection: additional, for a
// preview to show which backup each tier holds as its fallback (#1699).
//
// It describes the discovery placement's count, the one DisplacedBy is
// taken from. A backup the producer's own timestamp alone keeps is kept
// all the same (the producer pass only adds keeps), and shows in the
// verdicts rather than here.
type GFSTierSlots struct {
	Tier        GFSTier
	Granularity string
	// Keep is the tier's configured count, and len(Slots) always equals it
	// for an enabled tier: the filled slots first, newest bucket first,
	// then one empty slot per backup the set does not have yet.
	Keep  int
	Slots []GFSSlot
}

// GFSSlot is one slot of a tier.
type GFSSlot struct {
	// Number counts from 1, the newest bucket.
	Number int
	// Artifact is the backup holding the slot, nil for an empty one.
	Artifact *model.ArtifactID
	// Bucket is the first calendar day of the bucket the slot stands for
	// (the day itself, the week's first day by week_starts_on, the first
	// of the month), as YYYY-MM-DD in the policy's timezone. Empty for an
	// empty slot.
	Bucket string
	// Date is the calendar day the backup was placed on, YYYY-MM-DD.
	// Empty for an empty slot.
	Date string
}

// GFSSlots reports each tier's slots under selection: additional, over the
// same eligible backups and the same calendar GFSDecide decides with. It
// returns nil for the overlapping union, which has windows rather than
// slots.
func GFSSlots(now time.Time, cfg config.Retention, set model.BackupSetID, records []state.Record) ([]GFSTierSlots, error) {
	if cfg.Selection != config.RetentionSelectionAdditional {
		return nil, nil
	}
	in, err := gfsPrepare(now, cfg, set, records)
	if err != nil {
		return nil, err
	}
	chain := cfg.EffectiveTiers()
	tiers, err := gfsResolveChain(chain, in.today, in.weekStartDay)
	if err != nil {
		return nil, err
	}
	pass := gfsCountSlots(chain, tiers, in.today, in.eligible, gfsDiscoveryPlacement)

	out := make([]GFSTierSlots, 0, len(tiers))
	for ti, tb := range tiers {
		ts := GFSTierSlots{Tier: tb.tier, Granularity: chain[ti].Granularity, Keep: chain[ti].Keep}
		for i, h := range pass.held[ti] {
			a := h.artifact
			ts.Slots = append(ts.Slots, GFSSlot{Number: i + 1, Artifact: &a, Bucket: h.bucket.ymd(), Date: h.date.ymd()})
		}
		for n := len(ts.Slots) + 1; n <= chain[ti].Keep; n++ {
			ts.Slots = append(ts.Slots, GFSSlot{Number: n})
		}
		out = append(out, ts)
	}
	return out, nil
}

// ymd renders a civil date the way the wire and the CLI spell one.
func (c gfsCivilDate) ymd() string {
	return fmt.Sprintf("%04d-%02d-%02d", c.Year, int(c.Month), c.Day)
}
