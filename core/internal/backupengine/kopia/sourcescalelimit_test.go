package kopia_test

import (
	"context"
	"testing"

	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/model"
)

const (
	supportedFlatDirectoryEntries = 1_000_000
	millionEntryHeapCeiling       = int64(supportedFlatDirectoryEntries) * largeNSSnapshotBudget
)

func TestOneSourceStaysWithinTheDocumentedMemoryBound(t *testing.T) {
	entries := largeNSEntries(t)

	rep, _, info, snapshotCost := largeNSSnapshot(t, entries)

	verifyCost := largeNSMeasure(t, entries, func() {
		if _, err := rep.Verify(context.Background(), info.ID, backupengine.VerifyRequest{Level: model.LevelStructural}); err != nil {
			t.Fatalf("Verify over %d entries: %v", entries, err)
		}
	})

	for _, tc := range []struct {
		what   string
		budget uint64
		cost   largeNSCost
	}{
		{"snapshotting one source", largeNSSnapshotBudget, snapshotCost},
		{"verifying one source", largeNSVerifyBudget, verifyCost},
	} {
		ceiling := tc.budget * uint64(entries)

		t.Logf("%s of %d entries: %s (ceiling %s, documented %d-entry ceiling %s)",
			tc.what, entries, tc.cost, largeNSMiB(ceiling),
			supportedFlatDirectoryEntries, largeNSMiB(tc.budget*supportedFlatDirectoryEntries))

		if tc.cost.peakHeap > ceiling {
			t.Errorf("%s cost %s of peak heap against a documented ceiling of %s at this scale: "+
				"a deployment sized from this product's own documented figure would be sized too small",
				tc.what, largeNSMiB(tc.cost.peakHeap), largeNSMiB(ceiling))
		}
	}

	if int64(entries)*10 < supportedFlatDirectoryEntries {
		t.Errorf("this test measured %d entries and claims a bound at %d: the gap is too wide for the non-growth "+
			"assertion in largenamespace_test.go to carry, so either the measured scale or the documented one is wrong",
			entries, supportedFlatDirectoryEntries)
	}

	if millionEntryHeapCeiling <= 0 {
		t.Fatal("the documented ceiling overflowed, so nothing here is asserting a bound")
	}
}
