package service

import (
	"context"
	"strings"
	"testing"
)

func TestARecoverSetRowMarkedLostWithACopyStillRecordedSaysSo_1707(t *testing.T) {
	a := Artifact{
		ID: "production/postgres-primary/old.dump", State: "QUARANTINED_LOST", Quarantined: true, QuarantineIrrecoverable: true,
		Placements: []Placement{{Medium: "offsite", Status: "ACTIVE"}},
	}
	item, err := (&BackupService{}).planManyItem(context.Background(), a, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"marked lost", "may still be there", "do not delete", "recover " + a.ID} {
		if !strings.Contains(item.Message, want) {
			t.Errorf("message = %q, want it to contain %q", item.Message, want)
		}
	}
	a.Placements = nil
	item, _ = (&BackupService{}).planManyItem(context.Background(), a, "")
	if strings.Contains(item.Message, "may still be there") {
		t.Errorf("a row with no recorded copy said a copy may still be there: %q", item.Message)
	}
}
