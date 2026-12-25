package localread

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"sync"
	"testing"
	"time"
)

type fakeClock struct {
	mu  sync.Mutex
	now time.Time
}

func newFakeClock() *fakeClock { return &fakeClock{now: time.Now()} }

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) SleepUntil(ctx context.Context, t time.Time) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if t.After(c.now) {
		c.now = t
	}
	return ctx.Err()
}

type memFile struct {
	*bytes.Reader
	onRead func(n int)
}

func (m *memFile) Read(p []byte) (int, error) {
	n, err := m.Reader.Read(p)
	if n > 0 && m.onRead != nil {
		m.onRead(n)
	}
	return n, err
}

func (m *memFile) Close() error { return nil }

type memFS struct {
	files  map[string][]byte
	onRead func(n int)
}

func (m *memFS) Open(path string) (File, error) {
	b, ok := m.files[path]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return &memFile{Reader: bytes.NewReader(b), onRead: m.onRead}, nil
}

func (m *memFS) Stat(path string) (fs.FileInfo, error) { return nil, fs.ErrNotExist }

func payload(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i * 7)
	}
	return b
}

func TestLocalHash_RespectsMaxReadRate(t *testing.T) {
	const size = 50 << 20
	const rate = 10 << 20
	clock := newFakeClock()
	start := clock.Now()
	type stamp struct {
		at time.Time
		n  int
	}
	var mu sync.Mutex
	var reads []stamp
	mem := &memFS{files: map[string][]byte{"/f": payload(size)}}
	mem.onRead = func(n int) {
		mu.Lock()
		reads = append(reads, stamp{clock.Now(), n})
		mu.Unlock()
	}
	r := New(Options{Clock: clock, FS: mem, Limiter: NewBucket(rate, clock)})

	sum, n, err := r.SHA256(context.Background(), OpReconcile, "/f")
	if err != nil {
		t.Fatal(err)
	}
	want := sha256.Sum256(mem.files["/f"])
	if sum != hex.EncodeToString(want[:]) || n != size {
		t.Fatalf("digest or length wrong: n=%d", n)
	}
	if elapsed := clock.Now().Sub(start); elapsed < 5*time.Second {
		t.Fatalf("50 MB at 10 MB/s took %v, want at least 5s", elapsed)
	}
	for i := range reads {
		window := 0
		for j := i; j < len(reads) && reads[j].at.Sub(reads[i].at) < time.Second; j++ {
			window += reads[j].n
		}
		if window > rate+64<<10 {
			t.Fatalf("a 1s window read %d bytes, limit %d plus one buffer", window, rate)
		}
	}
}

func TestReadRate_SharedAcrossReconcileScrubAndRecoveryTest(t *testing.T) {
	const each = 20 << 20
	const rate = 10 << 20
	clock := newFakeClock()
	start := clock.Now()
	mem := &memFS{files: map[string][]byte{"/a": payload(each), "/b": payload(each), "/c": payload(each)}}
	r := New(Options{Clock: clock, FS: mem, Limiter: NewBucket(rate, clock)})

	var wg sync.WaitGroup
	for path, op := range map[string]Op{"/a": OpReconcile, "/b": OpScrub, "/c": OpRecoveryTest} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, _, err := r.SHA256(context.Background(), op, path); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()

	if elapsed := clock.Now().Sub(start); elapsed < 6*time.Second {
		t.Fatalf("60 MB through one 10 MB/s bucket took %v, want at least 6s", elapsed)
	}
	totals := r.Totals()
	for _, op := range []Op{OpReconcile, OpScrub, OpRecoveryTest} {
		if totals[op] != each {
			t.Fatalf("%s counted %d, want %d", op, totals[op], each)
		}
	}
}

func TestTransferAndDeleteGateAreCountedButNotPaced(t *testing.T) {
	clock := newFakeClock()
	start := clock.Now()
	mem := &memFS{files: map[string][]byte{"/a": payload(8 << 20)}}
	r := New(Options{Clock: clock, FS: mem, Limiter: NewBucket(1<<20, clock)})
	for _, op := range []Op{OpTransfer, OpDeleteGate} {
		if _, _, err := r.SHA256(context.Background(), op, "/a"); err != nil {
			t.Fatal(err)
		}
	}
	if !clock.Now().Equal(start) {
		t.Fatalf("unpaced ops moved the clock by %v", clock.Now().Sub(start))
	}
	if got := r.Totals(); got[OpTransfer] != 8<<20 || got[OpDeleteGate] != 8<<20 {
		t.Fatalf("totals %v", got)
	}
}

func TestZeroRateIsUnlimited(t *testing.T) {
	clock := newFakeClock()
	start := clock.Now()
	mem := &memFS{files: map[string][]byte{"/a": payload(8 << 20)}}
	r := New(Options{Clock: clock, FS: mem, Limiter: NewBucket(0, clock)})
	if _, _, err := r.SHA256(context.Background(), OpScrub, "/a"); err != nil {
		t.Fatal(err)
	}
	if !clock.Now().Equal(start) {
		t.Fatal("rate 0 must not pace")
	}
}

func TestWaitRefusesWhatWouldOutlastTheDeadline(t *testing.T) {
	clock := newFakeClock()
	start := clock.Now()
	mem := &memFS{files: map[string][]byte{"/a": payload(10 << 20)}}
	r := New(Options{Clock: clock, FS: mem, Limiter: NewBucket(1<<20, clock)})
	ctx, cancel := context.WithDeadline(context.Background(), clock.Now().Add(2*time.Second))
	defer cancel()
	_, _, err := r.SHA256(ctx, OpScrub, "/a")
	if !errors.Is(err, ErrWouldOutlastDeadline) {
		t.Fatalf("want ErrWouldOutlastDeadline, got %v", err)
	}
	if slept := clock.Now().Sub(start); slept > 2*time.Second {
		t.Fatalf("slept %v, past the 2s deadline", slept)
	}
}

func TestNilReaderIsThePlainOne(t *testing.T) {
	var r *Reader
	if len(r.Totals()) != 0 {
		t.Fatal("nil reader has totals")
	}
	if _, _, err := r.SHA256(context.Background(), OpScrub, "/does/not/exist"); err == nil {
		t.Fatal("want an error for a missing file")
	}
}
