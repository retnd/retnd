package retention

import (
	"os"
	"path/filepath"
	"testing"
)

// DisplacedBy is a note on a PruneDelete: the backup that took the slot,
// checked again right before the delete. A delete that became a REFUSE is
// not happening, so the note goes with it (#1699 review). The snapshot side
// pins the same rule in internal/snapshotretention.

func TestSetWideRefusalCarriesNoDisplacedBy_1699(t *testing.T) {
	bs, cfg, records := addPruneFixture(t)
	// The newest backup is the last known good. Its file going missing
	// holds every delete in the set, the one whose slot went to
	// d-2026-12-16 included.
	if err := os.Remove(filepath.Join(bs.LocalPath, addName(addToday))); err != nil {
		t.Fatalf("removing the last known good's copy: %v", err)
	}
	decided, err := PruneDecide(addNow, cfg, bs, records, AllLocal)
	if err != nil {
		t.Fatalf("PruneDecide: %v", err)
	}
	applied, err := PruneApplyWithCurrent(t.Context(), addNow, cfg, bs, records, AllLocal, nil, addCurrent(records, AllLocal))
	if err != nil {
		t.Fatalf("PruneApply: %v", err)
	}
	for name, verdicts := range map[string][]PruneVerdict{"PruneDecide": decided, "PruneApply": applied} {
		v := pruneFindVerdict(t, verdicts, "d-2026-12-15")
		if v.Action != PruneRefuse {
			t.Fatalf("%s: d-2026-12-15 is %s (%s), want REFUSE: the last known good has no copy", name, v.Action, v.Reason)
		}
		if v.DisplacedBy != nil {
			t.Errorf("%s: d-2026-12-15 is a REFUSE carrying DisplacedBy %s, which is a delete's note only", name, v.DisplacedBy.Name)
		}
	}
	pruneMustExist(t, filepath.Join(bs.LocalPath, "d-2026-12-15"))
}

func TestApplyRefusalCarriesNoDisplacedBy_1699(t *testing.T) {
	bs, cfg, records := addPruneFixture(t)
	if err := os.Remove(filepath.Join(bs.LocalPath, "d-2026-12-16")); err != nil {
		t.Fatalf("removing the successor's copy: %v", err)
	}
	applied, err := PruneApplyWithCurrent(t.Context(), addNow, cfg, bs, records, AllLocal, nil, addCurrent(records, AllLocal))
	if err != nil {
		t.Fatalf("PruneApply: %v", err)
	}
	v := pruneFindVerdict(t, applied, "d-2026-12-15")
	if v.Action != PruneRefuse {
		t.Fatalf("d-2026-12-15 is %s (%s), want REFUSE: the backup that took its slot has no copy", v.Action, v.Reason)
	}
	if v.DisplacedBy != nil {
		t.Errorf("d-2026-12-15 is a REFUSE carrying DisplacedBy %s, which is a delete's note only", v.DisplacedBy.Name)
	}
}
