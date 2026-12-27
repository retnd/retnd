package e2eproduction_test

import (
	"runtime"
	"runtime/debug"
	"testing"
)

// The scale budgets defend "memory does not scale with the source", which
// is a claim about the heap the engine HOLDS, not about how much garbage
// the collector has not got round to yet. A budget read off HeapInuse moves
// with GC pacing and with how loaded the machine is (the deep-tree shape,
// 128 entries and half a megabyte, read 125 MB on an idle run and 325 MB
// under the full gate, against a 256 MiB budget), so the gate failed on
// timing and said nothing about the source. See #1278.

// TestTheHeapSamplerIgnoresGarbageTheCollectorHasNotCollected pins that
// the sampler the scale shapes use counts live bytes only. With the
// collector off, 512 MiB of dead buffers stay in HeapInuse, and only
// the last 8 MiB buffer is still referenced.
func TestTheHeapSamplerIgnoresGarbageTheCollectorHasNotCollected(t *testing.T) {
	old := debug.SetGCPercent(-1)
	t.Cleanup(func() { debug.SetGCPercent(old) })

	// Start from a collected heap, so what earlier tests left behind is
	// not counted as live here.
	runtime.GC()

	peak := newHeapSampler()

	var sink []byte

	for range 64 {
		sink = make([]byte, 8<<20)
		for i := 0; i < len(sink); i += 4096 {
			sink[i] = 1
		}
	}

	peak.sample()

	got := peak.stop()

	runtime.KeepAlive(sink)

	const limit = 256 << 20

	if got > limit {
		t.Fatalf("the sampler read %d bytes with about 8 MiB live and 512 MiB of uncollected garbage; it must count what is live, not what is merely not yet freed (limit %d)", got, uint64(limit))
	}
}

func TestTheHeapSamplerDoesNotCountWhatAnEarlierTestLeft_1879(t *testing.T) {
	left := make([]byte, 320<<20)
	for i := 0; i < len(left); i += 4096 {
		left[i] = 1
	}

	runtime.GC()
	runtime.KeepAlive(left)

	const limit = 256 << 20

	if got := newHeapSampler().stop(); got > limit {
		t.Fatalf("a sampler that watched nothing read %d bytes, which is what the last collection before it counted (limit %d)", got, uint64(limit))
	}
}

func TestTheHeapSamplerSeesGrowthNoCollectionHasMarked_1879(t *testing.T) {
	old := debug.SetGCPercent(-1)
	t.Cleanup(func() { debug.SetGCPercent(old) })

	peak := newHeapSampler()

	held := make([]byte, 192<<20)
	for i := 0; i < len(held); i += 4096 {
		held[i] = 1
	}

	got := peak.stop()

	runtime.KeepAlive(held)

	if got < 192<<20 {
		t.Fatalf("the sampler read %d bytes with 192 MiB held and no collection since they were allocated; it must see growth since the last collection", got)
	}
}

func TestTheHeapSamplerKeepsACollectedPeakReleasedJustBeforeStop_1879(t *testing.T) {
	old := debug.SetGCPercent(-1)
	t.Cleanup(func() { debug.SetGCPercent(old) })

	peak := newHeapSampler()

	held := make([]byte, 400<<20)
	for i := 0; i < len(held); i += 4096 {
		held[i] = 1
	}

	runtime.GC()
	runtime.KeepAlive(held)

	if got := peak.stop(); got < 400<<20 {
		t.Fatalf("the sampler read %d bytes after a collection that marked 400 MiB, released just before stop; a peak the collector recorded must count", got)
	}
}

// TestTheHeapSamplerStillSeesWhatIsHeld is the control: a sampler that
// always reads zero would pass the test above, so a buffer that really is
// held must still show.
func TestTheHeapSamplerStillSeesWhatIsHeld(t *testing.T) {
	runtime.GC()

	peak := newHeapSampler()

	held := make([]byte, 192<<20)
	for i := 0; i < len(held); i += 4096 {
		held[i] = 1
	}

	// The live figure only moves when a collection finishes, so finish
	// one while the buffer is referenced.
	runtime.GC()

	got := peak.stop()

	runtime.KeepAlive(held)

	if got < 150<<20 {
		t.Fatalf("the sampler read %d bytes with 192 MiB held live; it must still see a real allocation", got)
	}
}
