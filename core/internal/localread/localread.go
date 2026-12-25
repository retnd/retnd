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
)

func AllOps() []Op {
	return []Op{OpReconcile, OpScrub, OpRecoveryTest, OpValidator, OpTransfer, OpDeleteGate}
}

func (o Op) paced() bool {
	switch o {
	case OpReconcile, OpScrub, OpRecoveryTest, OpValidator:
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
	r := &Reader{fs: opts.FS, limiter: opts.Limiter, totals: map[Op]int64{}}
	if r.fs == nil {
		r.fs = osFS{}
	} else {
		r.custom = true
	}
	return r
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
	return &countedFile{ctx: ctx, op: op, f: f, r: r}, nil
}

func (r *Reader) Stat(path string) (fs.FileInfo, error) {
	if r == nil {
		return os.Stat(path)
	}
	return r.fs.Stat(path)
}

func (o Op) idleIO() bool { return o == OpReconcile || o == OpScrub }

type hashed struct {
	sum string
	n   int64
	err error
}

func (r *Reader) SHA256(ctx context.Context, op Op, path string) (sum string, n int64, err error) {
	if !idleIOSupported || !op.idleIO() {
		return r.sha256(ctx, op, path)
	}
	done := make(chan hashed, 1)
	go func() {
		runtime.LockOSThread()
		if !setIdleIOPriority() {
			runtime.UnlockOSThread()
		}
		var h hashed
		h.sum, h.n, h.err = r.sha256(ctx, op, path)
		done <- h
	}()
	h := <-done
	return h.sum, h.n, h.err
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

func (r *Reader) Totals() map[Op]int64 {
	out := map[Op]int64{}
	if r == nil {
		return out
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for op, n := range r.totals {
		out[op] = n
	}
	return out
}

func (r *Reader) add(op Op, n int) {
	r.mu.Lock()
	r.totals[op] += int64(n)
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
		c.r.add(c.op, n)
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
