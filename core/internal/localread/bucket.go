package localread

import (
	"context"
	"sync"
	"time"
)

type Bucket struct {
	mu    sync.Mutex
	clock Clock
	rate  int64
	free  time.Time
}

func NewBucket(bytesPerSecond int64, clock Clock) *Bucket {
	return &Bucket{clock: clock, rate: bytesPerSecond}
}

func (b *Bucket) SetRate(bytesPerSecond int64) {
	b.mu.Lock()
	b.rate = bytesPerSecond
	b.mu.Unlock()
}

func (b *Bucket) Rate() int64 {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.rate
}

func (b *Bucket) Wait(ctx context.Context, op Op, n int) error {
	b.mu.Lock()
	if b.rate <= 0 {
		b.mu.Unlock()
		return ctx.Err()
	}
	start := b.clock.Now()
	if b.free.After(start) {
		start = b.free
	}
	end := start.Add(time.Duration(int64(n) * int64(time.Second) / b.rate))
	if deadline, ok := ctx.Deadline(); ok && end.After(deadline) {
		b.mu.Unlock()
		return ErrWouldOutlastDeadline
	}
	b.free = end
	b.mu.Unlock()
	return b.clock.SleepUntil(ctx, end)
}
