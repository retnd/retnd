package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/state"
)

func journalOf1707(t *testing.T, f retentionApplyFixture) *state.Journal {
	t.Helper()
	j, err := state.Open(context.Background(), filepath.Join(filepath.Dir(f.configPath), "state.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = j.Close() })
	return j
}

func artifactOf1707(t *testing.T, f retentionApplyFixture, name string) model.ArtifactID {
	t.Helper()
	id, err := model.NewArtifactID(f.set, name)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func applyRetention1707(t *testing.T, f retentionApplyFixture) {
	t.Helper()
	var code int
	out := captureStdout(t, func() {
		code = run([]string{"retention", "--config", f.configPath, "apply", f.set.String(), "--acknowledge"})
	})
	if code != 0 {
		t.Fatalf("retention apply: %d\n%s", code, out)
	}
}

func checkSetAfter1707(t *testing.T, f retentionApplyFixture, how string) {
	t.Helper()
	captureStderr(t, func() {
		captureStdout(t, func() {
			switch how {
			case "scrub":
				run([]string{"scrub", "--config", f.configPath, f.set.String()})
			case "cycle":
				run([]string{"run", "--config", f.configPath})
			case "validate":
				for _, n := range []string{"today.dump", "forty-days-old.dump", "four-hundred-days-old.dump", "kept-by-hand.dump"} {
					run([]string{"validate", "--config", f.configPath, f.set.String() + "/" + n})
				}
			}
		})
	})
}

func TestRetentionDeletedFilesStayCompleteAndAHandRemovedOneReadsLost_1707(t *testing.T) {
	for _, how := range []string{"scrub", "cycle", "validate"} {
		t.Run(how, func(t *testing.T) {
			f := writeRetentionApplyConfig(t)
			seedHashed1707(t, f, "today.dump", 0, "inside the daily window")
			seedHashed1707(t, f, "kept-by-hand.dump", 1, "inside the daily window too")
			seedHashed1707(t, f, "forty-days-old.dump", 40, "outside every window")
			seedHashed1707(t, f, "four-hundred-days-old.dump", 400, "outside every window as well")

			applyRetention1707(t, f)
			for _, n := range []string{"forty-days-old.dump", "four-hundred-days-old.dump"} {
				if _, err := os.Stat(filepath.Join(f.localDir, n)); !os.IsNotExist(err) {
					t.Fatalf("%s should have been deleted by the apply: %v", n, err)
				}
			}
			if err := os.Remove(filepath.Join(f.localDir, "kept-by-hand.dump")); err != nil {
				t.Fatal(err)
			}

			checkSetAfter1707(t, f, how)

			for _, n := range []string{"forty-days-old.dump", "four-hundred-days-old.dump"} {
				if got := stateOf1707(t, f, n); got != "COMPLETE" {
					t.Errorf("%s was deleted on purpose by retention and reads %s after a %s, want COMPLETE", n, got, how)
				}
			}
			if got := stateOf1707(t, f, "today.dump"); got != "COMPLETE" {
				t.Errorf("today.dump reads %s, want COMPLETE", got)
			}
			if how != "validate" {
				if got := stateOf1707(t, f, "kept-by-hand.dump"); got != "QUARANTINED_LOST" {
					t.Errorf("kept-by-hand.dump was removed by hand and reads %s after a %s, want QUARANTINED_LOST", got, how)
				}
			}
		})
	}
}

func TestAnApplyThatDiedAfterTheRemoveIsExplainedByItsIntent_1707(t *testing.T) {
	for _, how := range []string{"scrub", "cycle"} {
		t.Run(how, func(t *testing.T) {
			f := writeRetentionApplyConfig(t)
			seedHashed1707(t, f, "today.dump", 0, "inside the daily window")
			seedHashed1707(t, f, "forty-days-old.dump", 40, "outside every window")
			j := journalOf1707(t, f)
			artifact := artifactOf1707(t, f, "forty-days-old.dump")
			path := filepath.Join(f.localDir, "forty-days-old.dump")
			if _, err := j.RecordRetentionIntent(context.Background(), artifact, state.MediumLocal, time.Now()); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(path); err != nil {
				t.Fatal(err)
			}

			checkSetAfter1707(t, f, how)

			if got := stateOf1707(t, f, "forty-days-old.dump"); got != "COMPLETE" {
				t.Errorf("a file removed after its intent was written reads %s, want COMPLETE", got)
			}
			rows, err := j.RetentionDeletionsOf(context.Background(), artifact)
			if err != nil || len(rows) != 1 || !rows[0].Confirmed() {
				t.Errorf("the intent was not settled: %+v, %v", rows, err)
			}
			rec, _ := j.Get(context.Background(), artifact)
			if rec.Placements[0].Status != state.PlacementGone {
				t.Errorf("the placement is %s, want GONE", rec.Placements[0].Status)
			}
		})
	}
}

func TestAnApplyThatDiedBeforeTheRemoveChecksAsANormalCopy_1707(t *testing.T) {
	f := writeRetentionApplyConfig(t)
	seedHashed1707(t, f, "today.dump", 0, "inside the daily window")
	j := journalOf1707(t, f)
	artifact := artifactOf1707(t, f, "today.dump")
	path := filepath.Join(f.localDir, "today.dump")
	if _, err := j.RecordRetentionIntent(context.Background(), artifact, state.MediumLocal, time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}

	checkSetAfter1707(t, f, "scrub")
	if got := stateOf1707(t, f, "today.dump"); got != "COMPLETE" {
		t.Fatalf("a copy still on disk reads %s after a scrub, want COMPLETE", got)
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	checkSetAfter1707(t, f, "scrub")
	if got := stateOf1707(t, f, "today.dump"); got != "QUARANTINED_LOST" {
		t.Fatalf("a file removed by hand after a good check reads %s, want QUARANTINED_LOST: the old intent must not explain it", got)
	}
}

func TestAConfirmedDeleteDoesNotExcuseWrongBytesAtThePath_1707(t *testing.T) {
	f := writeRetentionApplyConfig(t)
	seedHashed1707(t, f, "forty-days-old.dump", 40, "outside every window")
	j := journalOf1707(t, f)
	ctx := context.Background()
	artifact := artifactOf1707(t, f, "forty-days-old.dump")
	path := filepath.Join(f.localDir, "forty-days-old.dump")
	id, err := j.RecordRetentionIntent(ctx, artifact, state.MediumLocal, time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if err := j.ConfirmRetentionDeletion(ctx, id, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("not the bytes that were backed up"), 0o644); err != nil {
		t.Fatal(err)
	}
	size := int64(33)
	if _, err := j.RecordTransition(ctx, state.Transition{
		Artifact: artifact, Key: "readopt", From: "COMPLETE", To: "COMPLETE", OccurredAt: time.Now().UTC(),
		Placement: &state.PlacementUpdate{Medium: state.MediumLocal, Location: path, Size: &size,
			Hash: "0000", HashAlg: "sha256", VerificationClass: state.VerificationContent, Status: state.PlacementActive},
	}); err != nil {
		t.Fatal(err)
	}

	checkSetAfter1707(t, f, "scrub")
	if got := stateOf1707(t, f, "forty-days-old.dump"); got != "QUARANTINED_LOST" {
		t.Fatalf("a copy with the wrong bytes reads %s, want QUARANTINED_LOST", got)
	}
}

func TestTheNextPreviewAfterAnApplyNamesNoDeletedBackup_1707(t *testing.T) {
	f := writeRetentionApplyConfig(t)
	seedHashed1707(t, f, "today.dump", 0, "inside the daily window")
	seedHashed1707(t, f, "forty-days-old.dump", 40, "outside every window")
	applyRetention1707(t, f)

	var code int
	out := captureStdout(t, func() {
		code = run([]string{"retention", "--config", f.configPath, f.set.String()})
	})
	if code != 0 {
		t.Fatalf("retention preview: %d\n%s", code, out)
	}
	if strings.Contains(out, "forty-days-old.dump") {
		t.Fatalf("a preview after the apply still names a backup that was deleted on purpose:\n%s", out)
	}
}
