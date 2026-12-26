package alert_test

import (
	"strings"
	"testing"

	"github.com/retnd/retnd/core/internal/alert"
	"github.com/retnd/retnd/core/internal/health"
)

func TestARefusedOffsiteCopyRaisesOneAlertForTheSet_1707(t *testing.T) {
	set := mustSetID(t, "production", "postgres-primary")
	h := health.BackupSetHealth{Set: set, State: health.Degraded, Placement: health.PlacementHealth{RefusedCopies: 2}}

	got := alert.BackupSetConditions(h, repeatedFailureThreshold)

	if len(got) != 1 || got[0].Kind != alert.RepeatedFailure || got[0].Scope != set.String() {
		t.Fatalf("conditions = %+v, want exactly one for the set", got)
	}
	if !strings.Contains(got[0].Detail, "no offsite copy") {
		t.Errorf("Detail = %q, want it to name the missing offsite copy", got[0].Detail)
	}
	again := alert.BackupSetConditions(h, repeatedFailureThreshold)
	if got[0].Subject() != again[0].Subject() {
		t.Errorf("the same refusal produced two different alert subjects, so every poll would open a new alert")
	}
}

func TestARefusalAddsNoSecondAlertToASetThatAlreadyAlertsOnFailures_1707(t *testing.T) {
	set := mustSetID(t, "production", "postgres-primary")
	h := health.BackupSetHealth{Set: set, State: health.Degraded, Failures: repeatedFailureThreshold, Placement: health.PlacementHealth{RefusedCopies: 1}}

	if got := alert.BackupSetConditions(h, repeatedFailureThreshold); len(got) != 1 {
		t.Fatalf("conditions = %+v, want one", got)
	}
}

func TestNoRefusalNoAlert_1707(t *testing.T) {
	set := mustSetID(t, "production", "postgres-primary")
	h := health.BackupSetHealth{Set: set, State: health.Healthy}
	if got := alert.BackupSetConditions(h, repeatedFailureThreshold); len(got) != 0 {
		t.Fatalf("conditions = %+v, want none", got)
	}
}
