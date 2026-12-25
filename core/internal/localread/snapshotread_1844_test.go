package localread

import (
	"context"
	"testing"
	"time"
)

func TestASnapshotReadIsCountedAndSharesThePacedBucket_1844(t *testing.T) {
	const each = 20 << 20
	const rate = 10 << 20
	clock := newFakeClock()
	start := clock.Now()
	r := New(Options{Clock: clock, Limiter: NewBucket(rate, clock)})

	for _, op := range []Op{OpSnapshotRead, OpScrub} {
		for read := 0; read < each; read += chunk {
			if err := r.Pace(context.Background(), op, chunk); err != nil {
				t.Fatalf("Pace(%s): %v", op, err)
			}
		}
	}

	if elapsed := clock.Now().Sub(start); elapsed < 4*time.Second {
		t.Errorf("40 MB through one 10 MB/s bucket took %v, want at least 4s: the snapshot read must wait in the same queue as the scrub", elapsed)
	}
	totals := r.Totals()
	if totals[OpSnapshotRead] != each || totals[OpScrub] != each {
		t.Errorf("totals %v, want %d counted for snapshot_read and for scrub", totals, each)
	}
}

func TestASnapshotReadIsOneOfTheOpsThatArePaced_1844(t *testing.T) {
	found := false
	for _, op := range AllOps() {
		if op == OpSnapshotRead {
			found = true
		}
	}
	if !found || !OpSnapshotRead.paced() {
		t.Errorf("snapshot_read listed %v and paced %v, want both", found, OpSnapshotRead.paced())
	}
}

func TestAPacedReadThatWouldOutlastItsDeadlineIsStopped_1844(t *testing.T) {
	clock := newFakeClock()
	r := New(Options{Clock: clock, Limiter: NewBucket(1<<20, clock)})
	ctx, cancel := context.WithDeadline(context.Background(), clock.Now().Add(time.Second))
	defer cancel()

	if err := r.Pace(ctx, OpSnapshotRead, 8<<20); err != ErrWouldOutlastDeadline {
		t.Errorf("Pace over the deadline: %v, want ErrWouldOutlastDeadline", err)
	}
}
