package reconcile

import (
	"context"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/lifecycle"
)

func TestIssue1831_AHashRecordedForTheCopyThatDiffersFromTheIdentityRowQueuesItForTheScrub(t *testing.T) {
	rig := newMetadataRig(t, lifecycle.Complete, "a.dump")
	rig.reconcile(t)
	artifact := rig.order[0]
	rec, err := rig.journal.Get(context.Background(), artifact)
	if err != nil {
		t.Fatal(err)
	}
	rec.LocalHash = "0000000000000000000000000000000000000000000000000000000000000000"
	checker := localChecker{checks: rig.journal, reads: rig.deps.Reads, now: func() time.Time { return time.Now().Add(time.Hour) }}

	verdict, err := checker.check(context.Background(), rec)
	if err != nil {
		t.Fatal(err)
	}
	if verdict.Verdict != localValid || !verdict.Changed {
		t.Errorf("a row whose hash is not the journal's hash was waved through: %+v", verdict)
	}
	if _, queued := rig.changed(t)[artifact]; !queued {
		t.Error("the copy was not queued for the scrub")
	}
	if got := rig.fs.total(); got != 0 {
		t.Errorf("reconcile read %d content bytes to find that out", got)
	}
}
