package localread

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"os"
	"runtime"
	"sort"
	"sync"
	"time"

	"github.com/retnd/retnd/core/internal/fsopen"
)

type Op string

const (
	OpReconcile    Op = "reconcile"
	OpScrub        Op = "scrub"
	OpRecoveryTest Op = "recovery_test"
	OpValidator    Op = "validator"
	OpTransfer     Op = "transfer"
	OpDeleteGate   Op = "delete_gate"
	OpSnapshotRead Op = "snapshot_read"
)

func AllOps() []Op {
	return []Op{OpReconcile, OpScrub, OpRecoveryTest, OpValidator, OpTransfer, OpDeleteGate, OpSnapshotRead}
}

func (o Op) paced() bool {
	switch o {
	case OpReconcile, OpScrub, OpRecoveryTest, OpValidator, OpSnapshotRead:
		return true
	}
	return false
}

type File interface {
	io.Reader
	io.Seeker
	io.Closer
}

type FS interface {
	Open(path string) (File, error)
	Stat(path string) (fs.FileInfo, error)
}

type Limiter interface {
	Wait(ctx context.Context, op Op, n int) error
}

type Clock interface {
	Now() time.Time
	SleepUntil(ctx context.Context, t time.Time) error
}

type Options struct {
	Clock   Clock
	Limiter Limiter
	FS      FS
}

type Reader struct {
	fs      FS
	custom  bool
	limiter Limiter

	mu     sync.Mutex
	totals map[Op]int64

	clock    Clock
	started  time.Time
	dayStart time.Time
	dayBase  map[Op]int64

	parent *Reader

	byKey   map[string]int64
	written map[string]int64
	key     func(path string) string
}

const chunk = 64 << 10

var ErrWouldOutlastDeadline = errors.New("localread: the read rate limit would keep this read past its deadline")

type osFS struct{ regularOnly bool }

func (o osFS) Open(path string) (File, error) {
	if o.regularOnly {
		return fsopen.OpenRegular(path)
	}
	return os.Open(path)
}

func (osFS) Stat(path string) (fs.FileInfo, error) { return os.Stat(path) }

func (o Op) regularOnly() bool { return o == OpScrub || o == OpRecoveryTest }

func (r *Reader) fsFor(regular bool) FS {
	if r != nil && r.custom {
		return r.fs
	}
	return osFS{regularOnly: regular}
}

func New(opts Options) *Reader {
	r := &Reader{fs: opts.FS, limiter: opts.Limiter, totals: map[Op]int64{}, byKey: map[string]int64{}, written: map[string]int64{}, clock: opts.Clock, dayBase: map[Op]int64{}}
	if r.clock == nil {
		r.clock = SystemClock{}
	}
	r.started = r.clock.Now()
	r.dayStart = startOfDay(r.started)
	if r.fs == nil {
		r.fs = osFS{}
	} else {
		r.custom = true
	}
	return r
}

func (r *Reader) Pace(ctx context.Context, op Op, n int) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if r == nil || n <= 0 {
		return nil
	}
	r.add(op, "", n)
	if r.limiter != nil && op.paced() {
		return r.limiter.Wait(ctx, op, n)
	}
	return nil
}

func (r *Reader) Open(ctx context.Context, op Op, path string) (io.ReadSeekCloser, error) {
	return r.open(ctx, op, path, op.regularOnly())
}

func (r *Reader) OpenRegular(ctx context.Context, op Op, path string) (io.ReadSeekCloser, error) {
	return r.open(ctx, op, path, true)
}

func (r *Reader) open(ctx context.Context, op Op, path string, regular bool) (io.ReadSeekCloser, error) {
	f, err := r.fsFor(regular).Open(path)
	if err != nil {
		return nil, err
	}
	if r == nil {
		return f, nil
	}
	key := r.root().keyFor(path)
	return &countedFile{ctx: ctx, op: op, f: f, r: r, key: key}, nil
}

func (r *Reader) Stat(path string) (fs.FileInfo, error) {
	if r == nil {
		return os.Stat(path)
	}
	return r.fs.Stat(path)
}

func (o Op) idleIO() bool { return o == OpReconcile || o == OpScrub }

func (r *Reader) OnIdleThread(op Op, fn func()) {
	if !idleIOSupported || !op.idleIO() {
		fn()
		return
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		runtime.LockOSThread()
		if !setIdleIOPriority() {
			runtime.UnlockOSThread()
		}
		fn()
	}()
	<-done
}

func (r *Reader) SHA256(ctx context.Context, op Op, path string) (sum string, n int64, err error) {
	r.OnIdleThread(op, func() { sum, n, err = r.sha256(ctx, op, path) })
	return sum, n, err
}

func (r *Reader) sha256(ctx context.Context, op Op, path string) (sum string, n int64, err error) {
	f, err := r.Open(ctx, op, path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err = io.Copy(h, f)
	if err != nil {
		return "", n, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func startOfDay(t time.Time) time.Time {
	y, m, d := t.Date()
	return time.Date(y, m, d, 0, 0, 0, 0, t.Location())
}

func (r *Reader) WithoutLimit() *Reader {
	if r == nil {
		return nil
	}
	root := r
	for root.parent != nil {
		root = root.parent
	}
	return &Reader{fs: r.fs, custom: r.custom, parent: root}
}

func (r *Reader) rollDay() {
	if day := startOfDay(r.clock.Now()); day.After(r.dayStart) {
		r.dayBase = map[Op]int64{}
		for op, n := range r.totals {
			r.dayBase[op] = n
		}
		r.dayStart = day
	}
}

func (r *Reader) Today() (map[Op]int64, time.Time) {
	out := map[Op]int64{}
	if r == nil {
		return out, time.Time{}
	}
	if r.parent != nil {
		return r.parent.Today()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rollDay()
	for op, n := range r.totals {
		if d := n - r.dayBase[op]; d > 0 {
			out[op] = d
		}
	}
	since := r.dayStart
	if r.started.After(since) {
		since = r.started
	}
	return out, since
}

func (r *Reader) Totals() map[Op]int64 {
	out := map[Op]int64{}
	if r == nil {
		return out
	}
	if r.parent != nil {
		return r.parent.Totals()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for op, n := range r.totals {
		out[op] = n
	}
	return out
}

func (r *Reader) add(op Op, key string, n int) {
	if r.parent != nil {
		r.parent.add(op, key, n)
		return
	}
	r.mu.Lock()
	r.rollDay()
	r.totals[op] += int64(n)
	r.byKey[key] += int64(n)
	r.mu.Unlock()
}

func Delta(before, after map[Op]int64) map[Op]int64 {
	out := map[Op]int64{}
	for op, n := range after {
		if d := n - before[op]; d > 0 {
			out[op] = d
		}
	}
	return out
}

func Sorted(m map[Op]int64) []Op {
	ops := make([]Op, 0, len(m))
	for op := range m {
		ops = append(ops, op)
	}
	sort.Slice(ops, func(i, j int) bool { return ops[i] < ops[j] })
	return ops
}

type countedFile struct {
	ctx context.Context
	op  Op
	f   File
	r   *Reader
	key string
}

func (c *countedFile) Read(p []byte) (int, error) {
	if err := c.ctx.Err(); err != nil {
		return 0, err
	}
	paced := c.r.limiter != nil && c.op.paced()
	if paced && len(p) > chunk {
		p = p[:chunk]
	}
	n, err := c.f.Read(p)
	if n > 0 {
		c.r.add(c.op, c.key, n)
		if paced {
			if werr := c.r.limiter.Wait(c.ctx, c.op, n); werr != nil {
				return n, werr
			}
		}
	}
	return n, err
}

func (c *countedFile) Seek(offset int64, whence int) (int64, error) { return c.f.Seek(offset, whence) }
func (c *countedFile) Close() error                                 { return c.f.Close() }

type rated interface {
	SetRate(bytesPerSecond int64)
	Rate() int64
}

func (r *Reader) SetRate(bytesPerSecond int64) {
	if r == nil {
		return
	}
	if l, ok := r.limiter.(rated); ok {
		l.SetRate(bytesPerSecond)
	}
}

func (r *Reader) Rate() int64 {
	if r == nil {
		return 0
	}
	if l, ok := r.limiter.(rated); ok {
		return l.Rate()
	}
	return 0
}
