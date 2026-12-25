package localread

import (
	"context"
	"sync"
)

type Bucket struct {
	mu    sync.Mutex
	clock Clock
	rate  int64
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
	return b.clock.SleepUntil(ctx, b.clock.Now())
}
