package retention

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestGFSSlotsNamesTheNinetyDayGoldensSlots_1699 is D13's worked table
// read as slots: 90 days of one backup a day up to Thursday 2026-12-17
// under 7/5/12. Daily holds the seven newest days, weekly the Sundays of
// the five weeks before the two daily already covers, monthly the ends of
// November, October and September, and monthly's other nine slots are
// empty because the history is only 90 days old.
func TestGFSSlotsNamesTheNinetyDayGoldensSlots_1699(t *testing.T) {
	set := gfsMustSet(t, "production", "postgres-primary")
	records := addDaily(t, set, addDay(2026, 9, 19), addDay(2026, 12, 17), nil, nil)
	cfg := addPolicy(t, addChain7512)
	now := addDay(2026, 12, 17).Add(20 * time.Hour)

	slots, err := GFSSlots(now, cfg, set, records)
	if err != nil {
		t.Fatalf("GFSSlots: %v", err)
	}
	render := func(ts GFSTierSlots) string {
		var parts []string
		for _, s := range ts.Slots {
			if s.Artifact == nil {
				parts = append(parts, fmt.Sprintf("%d:-", s.Number))
				continue
			}
			parts = append(parts, fmt.Sprintf("%d:%s@%s", s.Number, s.Date, s.Bucket))
		}
		return string(ts.Tier) + " " + strings.Join(parts, " ")
	}
	want := []string{
		"DAILY 1:2026-12-17@2026-12-17 2:2026-12-16@2026-12-16 3:2026-12-15@2026-12-15 4:2026-12-14@2026-12-14 5:2026-12-13@2026-12-13 6:2026-12-12@2026-12-12 7:2026-12-11@2026-12-11",
		"WEEKLY 1:2026-12-06@2026-11-30 2:2026-11-29@2026-11-23 3:2026-11-22@2026-11-16 4:2026-11-15@2026-11-09 5:2026-11-08@2026-11-02",
		"MONTHLY 1:2026-11-30@2026-11-01 2:2026-10-31@2026-10-01 3:2026-09-30@2026-09-01 4:- 5:- 6:- 7:- 8:- 9:- 10:- 11:- 12:-",
	}
	if len(slots) != len(want) {
		t.Fatalf("got %d tiers, want %d", len(slots), len(want))
	}
	for i, w := range want {
		if got := render(slots[i]); got != w {
			t.Errorf("tier %d:\n got  %s\n want %s", i, got, w)
		}
	}

	// Every filled slot is a backup the verdicts keep under that tier, and
	// nothing else is kept by a tier: the slots and the verdicts are one
	// count read two ways.
	verdicts, err := GFSDecide(now, cfg, set, records)
	if err != nil {
		t.Fatalf("GFSDecide: %v", err)
	}
	inSlots := map[string]GFSTier{}
	for _, ts := range slots {
		for _, s := range ts.Slots {
			if s.Artifact != nil {
				inSlots[s.Artifact.Name] = ts.Tier
			}
		}
	}
	for _, v := range verdicts {
		tier, held := inSlots[v.Artifact.Name]
		if v.Keep != held {
			t.Errorf("%s: Keep=%v but in a slot=%v", v.Artifact.Name, v.Keep, held)
		}
		if held && (len(v.Tiers) != 1 || v.Tiers[0].Tier != tier) {
			t.Errorf("%s: slot tier %s, verdict tiers %v", v.Artifact.Name, tier, v.Tiers)
		}
	}
}

// TestGFSSlotsIsNilUnderTheOverlappingUnion_1699: the union has windows,
// not slots, and a preview of it carries none.
func TestGFSSlotsIsNilUnderTheOverlappingUnion_1699(t *testing.T) {
	set := gfsMustSet(t, "production", "postgres-primary")
	records := addDaily(t, set, addDay(2026, 12, 1), addDay(2026, 12, 17), nil, nil)
	cfg := addPolicy(t, addChain7512)
	cfg.Selection = ""
	slots, err := GFSSlots(addDay(2026, 12, 17), cfg, set, records)
	if err != nil || slots != nil {
		t.Fatalf("GFSSlots under overlapping = %v, %v; want nil, nil", slots, err)
	}
}
