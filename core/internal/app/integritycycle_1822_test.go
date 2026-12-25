package app

import (
	"bytes"
	"context"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/localread"
)

func TestScheduledCycle_IntegrityCycleThatOutrunsTheIntervalRestsFromItsEndAndSaysSo(t *testing.T) {
	f := newOverrunFixture1822(t)
	content := bytes.Repeat([]byte("0123456789abcdef"), 1<<16)
	seedHashedArtifact1822(t, context.Background(), f.journal.Journal, f.set, "big.dump", content)

	f.svc.Config.Sources[0].BackupSets[0].AssuranceConfig = &config.AssuranceOverride{Priority: config.PriorityIntegrity}
	if err := f.svc.Config.ResolveAssurance(); err != nil {
		t.Fatal(err)
	}
	f.svc.Reads = localread.New(localread.Options{})

	report := f.cycleTaking(90 * time.Minute)

	if got := report.BytesRead[string(localread.OpReconcile)]; got < int64(len(content)) {
		t.Fatalf("an integrity cycle read %d reconcile bytes, want at least the %d of the copy: the fixture is not exercising integrity", got, len(content))
	}
	if got, want := f.svc.NextPollWake(f.clock.Now()), time.Hour; got != want {
		t.Errorf("NextPollWake after a 90 minute integrity pass = %s, want %s from the end of the pass", got, want)
	}
	events := eventsOf(t, f.stream, "cycle_overran")
	if len(events) != 1 {
		t.Fatalf("cycle_overran events = %d, want 1\n%s", len(events), f.stream.String())
	}
	if events[0]["duration"] != float64((90*time.Minute).Nanoseconds()) || events[0]["poll_interval"] != float64(time.Hour.Nanoseconds()) {
		t.Errorf("cycle_overran = %v, want duration 90m and poll_interval 1h", events[0])
	}
	ends := eventsOf(t, f.stream, "cycle_end")
	if len(ends) != 1 || ends[0]["bytes_read"] == nil {
		t.Errorf("cycle_end = %v, want one line that still carries bytes_read next to the overrun", ends)
	}
}
