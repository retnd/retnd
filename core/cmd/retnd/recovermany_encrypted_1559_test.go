package main

import (
	"strings"
	"testing"

	"github.com/retnd/retnd/core/service"
)

func encryptedSkip1559(id string) service.RecoverManyItem {
	return service.RecoverManyItem{ArtifactID: id, Status: service.RecoverManySkipped, Code: service.RecoveryCopyEncrypted, Message: "the copy of this backup on offsite is encrypted (key k1) and retnd recover does not decrypt"}
}

func TestSeveralBackupsThatAreOnlyEncryptedExitPartialNotZero1559(t *testing.T) {
	res := service.RecoverManyResult{
		Items:  []service.RecoverManyItem{encryptedSkip1559("a/b/one"), encryptedSkip1559("a/b/two")},
		Totals: service.RecoverManyTotals{Count: 2, Skipped: 2},
	}
	if got := manyExit(res); got != exitRecoverPartial {
		t.Fatalf("exit = %d, want %d: nothing was recovered, so 0 would say it all worked", got, exitRecoverPartial)
	}
}

func TestABackupThatIsNotARestorePointStillExitsZero1559(t *testing.T) {
	res := service.RecoverManyResult{
		Items: []service.RecoverManyItem{
			{ArtifactID: "a/b/one", Status: service.RecoverManyRecovered},
			{ArtifactID: "a/b/two", Status: service.RecoverManySkipped, Code: "NOT_A_RESTORE_POINT"},
		},
		Totals: service.RecoverManyTotals{Count: 2, Recovered: 1, Skipped: 1},
	}
	if got := manyExit(res); got != exitOK {
		t.Fatalf("exit = %d, want %d", got, exitOK)
	}
}

func TestTheManyResultCountsEncryptedBackupsApartFromSkippedOnes1559(t *testing.T) {
	res := service.RecoverManyResult{
		Items: []service.RecoverManyItem{
			encryptedSkip1559("a/b/one"),
			{ArtifactID: "a/b/two", Status: service.RecoverManySkipped, Code: "NOT_A_RESTORE_POINT"},
		},
		Totals: service.RecoverManyTotals{Count: 2, Skipped: 2},
	}
	out := captureStdout(t, func() { printManyResult(res) })
	for _, want := range []string{"skipped: 1\n", "encrypted, open by hand: 1\n", "encrypted, open by hand: a/b/one"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestTheManyPlanDoesNotCallEncryptedBackupsNotRestorePoints1559(t *testing.T) {
	plan := service.RecoverManyPlan{
		Items:  []service.RecoverManyItem{encryptedSkip1559("a/b/one")},
		Totals: service.RecoverManyTotals{Count: 1, Skipped: 1},
	}
	out := captureStdout(t, func() { printManyPlan(plan, false) })
	if !strings.Contains(out, "not a restore point 0, encrypted and to open by hand 1") {
		t.Errorf("the plan line is wrong:\n%s", out)
	}
}
