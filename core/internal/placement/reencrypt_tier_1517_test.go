package placement_test

import (
	"errors"
	"strings"
	"testing"

)

func tierHeldWorld(t *testing.T) *reencWorld {
	t.Helper()
	w := newReencWorld(t)
	w.tiers.selected = true
	w.tiers.why = "the daily tier selects it (window) and its medium is \"" + testMedium + "\""
	return w
}

func TestTheDryRunRefusesAReencryptWhileATierStillSelectsTheOldCopy_1517(t *testing.T) {
	w := tierHeldWorld(t)
	err := w.engine.CheckEncryptExisting(w.ctx, w.plan(mediumB))
	if err == nil {
		t.Fatal("CheckEncryptExisting = nil, want a refusal while a tier still selects the old copy")
	}
	for _, want := range []string{"daily", testMedium, mediumB, "retnd settings patch --tier-medium", w.oldKey.ID} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal does not name %q:\n%v", want, err)
		}
	}
	if w.tiers.asked == 0 {
		t.Error("the check never asked the retention tier guard")
	}
}

func TestARunRefusesAReencryptBeforeAnythingIsWrittenWhileATierStillSelectsTheOldCopy_1517(t *testing.T) {
	w := tierHeldWorld(t)
	before := len(w.moves())
	report := w.reencrypt()
	if report.Planned != 0 || report.Refused != 1 || report.Completed != 0 {
		t.Fatalf("report %+v, want nothing planned and the copy refused", report)
	}
	if len(report.Outcomes) != 1 || report.Outcomes[0].Err == nil || !strings.Contains(report.Outcomes[0].Refused, "retnd settings patch --tier-medium") {
		t.Fatalf("outcomes %+v, want one refusal naming the tier command", report.Outcomes)
	}
	if got := len(w.moves()); got != before {
		t.Fatalf("%d move(s) after the refusal, want %d: something was planned", got, before)
	}
	if obj := w.medium.bytesAt(w.keyB); len(obj) != 0 {
		t.Fatalf("%d bytes were written to %s before the refusal", len(obj), mediumB)
	}
	w.sourceIntact("after a refused run")
}

func TestAReencryptIsRefusedWhenTheTierGuardCannotAnswer_1517(t *testing.T) {
	t.Run("the guard fails", func(t *testing.T) {
		w := newReencWorld(t)
		w.tiers.err = errors.New("the journal would not answer")
		if err := w.engine.CheckEncryptExisting(w.ctx, w.plan(mediumB)); err == nil || !strings.Contains(err.Error(), "retnd settings patch --tier-medium") {
			t.Fatalf("CheckEncryptExisting = %v, want the tier refusal", err)
		}
	})
	t.Run("no guard is configured", func(t *testing.T) {
		w := newReencWorld(t)
		w.engine.Tiers = nil
		if err := w.engine.CheckEncryptExisting(w.ctx, w.plan(mediumB)); err == nil || !strings.Contains(err.Error(), "retnd settings patch --tier-medium") {
			t.Fatalf("CheckEncryptExisting = %v, want the tier refusal", err)
		}
	})
}

func TestAReencryptStillRunsWhenNoTierSelectsTheOldCopy_1517(t *testing.T) {
	w := newReencWorld(t)
	if err := w.engine.CheckEncryptExisting(w.ctx, w.plan(mediumB)); err != nil {
		t.Fatalf("CheckEncryptExisting = %v, want nil when no tier selects the old copy", err)
	}
}
