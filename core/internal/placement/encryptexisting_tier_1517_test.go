package placement_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/internal/placement"
)

func tierHeldRetroWorld(t *testing.T) *retroWorld {
	t.Helper()
	w := newRetroWorld(t)
	w.tiers.selected = true
	w.tiers.why = "the daily tier selects it (window) and its medium is \"" + testMedium + "\""
	return w
}

func TestTheEncryptExistingCheckRefusesAPlaintextCopyATierStillSelects_1517(t *testing.T) {
	w := tierHeldRetroWorld(t)
	err := w.engine.CheckEncryptExisting(w.ctx, w.plan()[0])
	if !errors.Is(err, placement.ErrReencryptTierStillSelects) {
		t.Fatalf("CheckEncryptExisting = %v, want ErrReencryptTierStillSelects while a tier still selects the plaintext copy", err)
	}
	for _, want := range []string{"daily", testMedium, mediumB, "plaintext", "retnd settings patch --tier-medium"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal does not name %q:\n%v", want, err)
		}
	}
	if w.tiers.asked == 0 {
		t.Error("the check never asked the retention tier guard")
	}
}

func TestAnEncryptExistingRunWritesNothingForAPlaintextCopyATierStillSelects_1517(t *testing.T) {
	w := tierHeldRetroWorld(t)
	before := len(w.moves())
	report := w.encryptExisting()
	if report.Planned != 0 || report.Refused != 1 || report.Completed != 0 {
		phase := ""
		if moves := w.moves(); len(moves) > before {
			phase = moves[len(moves)-1].Phase
		}
		t.Fatalf("report %+v (last move phase %q), want nothing planned and the plaintext copy refused", report, phase)
	}
	if len(report.Outcomes) != 1 || !errors.Is(report.Outcomes[0].Err, placement.ErrReencryptTierStillSelects) {
		t.Fatalf("outcomes %+v, want one tier refusal", report.Outcomes)
	}
	if got := len(w.moves()); got != before {
		t.Fatalf("%d move(s) after the refusal, want %d", got, before)
	}
	if w.medium.has(w.keyB) {
		t.Fatalf("bytes reached %s before the refusal", mediumB)
	}
	w.plaintextIntact("after a refused run")
}

func TestAnEncryptExistingIsRefusedWhenTheTierGuardCannotAnswer_1517(t *testing.T) {
	t.Run("the guard fails", func(t *testing.T) {
		w := newRetroWorld(t)
		w.tiers.err = errors.New("the journal would not answer")
		if err := w.engine.CheckEncryptExisting(w.ctx, w.plan()[0]); !errors.Is(err, placement.ErrReencryptTierStillSelects) {
			t.Fatalf("CheckEncryptExisting = %v, want the tier refusal", err)
		}
	})
	t.Run("no guard is configured", func(t *testing.T) {
		w := newRetroWorld(t)
		w.engine.Tiers = nil
		if err := w.engine.CheckEncryptExisting(w.ctx, w.plan()[0]); !errors.Is(err, placement.ErrReencryptTierStillSelects) {
			t.Fatalf("CheckEncryptExisting = %v, want the tier refusal", err)
		}
	})
}

func TestAnEncryptExistingStillRunsWhenNoTierSelectsThePlaintextCopy_1517(t *testing.T) {
	w := newRetroWorld(t)
	if err := w.engine.CheckEncryptExisting(w.ctx, w.plan()[0]); err != nil {
		t.Fatalf("CheckEncryptExisting = %v, want nil when no tier selects the plaintext copy", err)
	}
}
