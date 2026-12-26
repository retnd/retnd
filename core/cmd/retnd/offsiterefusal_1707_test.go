package main

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/app"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/placement"
	"github.com/retnd/retnd/core/internal/state"
)

func TestTheArtifactViewNamesARefusedOffsiteCopyAndTheNextStep_1707(t *testing.T) {
	art := model.ArtifactID{Set: model.BackupSetID{Source: "production", Set: "pg"}, Name: "three.dump"}
	since := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	d := app.ArtifactDetail{
		Record:          state.Record{Artifact: art, State: "COMPLETE"},
		OffsiteRefusals: []placement.Refusal{{Medium: "offsite_s3", Since: since, Reason: "the key is taken", NextStep: placement.OccupiedAdvice}},
	}

	out := captureStdout(t, func() { printArtifactDetail(d) })

	for _, want := range []string{"offsite_copy:", "REFUSED on offsite_s3", "2026-12-25T10:00:00Z", "the key is taken", placement.OccupiedAdvice} {
		if !strings.Contains(out, want) {
			t.Errorf("the artifact view does not say %q:\n%s", want, out)
		}
	}

	plain := captureStdout(t, func() {
		printArtifactDetail(app.ArtifactDetail{Record: state.Record{Artifact: art, State: "COMPLETE"}})
	})
	if strings.Contains(plain, "offsite_copy") {
		t.Errorf("an artifact nobody refused gained an offsite_copy line:\n%s", plain)
	}
}

func refusedReport(landed int) app.CycleReport {
	art := func(n string) model.ArtifactID {
		return model.ArtifactID{Set: model.BackupSetID{Source: "production", Set: "pg"}, Name: n}
	}
	report := app.CycleReport{}
	report.Moves.Outcomes = append(report.Moves.Outcomes, placement.Outcome{
		Artifact: art("three.dump"),
		Refused:  placement.ErrRecentlyRefused.Error() + ": " + placement.OccupiedReasonPrefix + ": detail",
	})
	for i := 0; i < landed; i++ {
		report.Moves.Outcomes = append(report.Moves.Outcomes, placement.Outcome{Artifact: art("other.dump"), Phase: placement.Done})
	}
	report.Moves.Completed = landed
	return report
}

func TestTheRunSummaryNamesAFileThatHasNoOffsiteCopyBecauseItsKeyIsTaken_1707(t *testing.T) {
	for _, landed := range []int{0, 2} {
		var stderr bytes.Buffer
		code := moveExit(&stderr, refusedReport(landed))

		out := stderr.String()
		if !strings.Contains(out, "production/pg/three.dump") || !strings.Contains(out, "no offsite copy") || !strings.Contains(out, "artifacts <id>") {
			t.Errorf("landed=%d: the summary does not name the file, say it has no offsite copy and point to the next step:\n%s", landed, out)
		}
		wantCode := 0
		if landed == 0 {
			wantCode = 1
		}
		if code != wantCode {
			t.Errorf("landed=%d: exit code %d, want %d (the same rule as any other file that did not get its offsite copy)", landed, code, wantCode)
		}
	}
}
