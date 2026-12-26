package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"time"

	"github.com/retnd/retnd/core/internal/obs"
	"github.com/retnd/retnd/core/internal/recovery/budget"
	"github.com/retnd/retnd/core/internal/recovery/export"
	"github.com/retnd/retnd/core/internal/transport"
)

// A browser download is streamed, not staged (EPIC Q, owner decisions 3 and
// 4).
//
// # What changed and why
//
// The staged download copied the whole artifact to a file, hashed it there
// and only then sent it. That kept anything wrong from leaving the host and
// cost one staging disk per download, a wait for the whole read before the
// first byte, and a file to clean up when the client walked away. A client
// that stopped, or a server that crashed, could not resume: the next
// attempt staged it all again.
//
// Now the proof comes in front of the stream. Redeeming a download:
//
//  1. re-plans from the journal as it is now (a copy deleted or repointed
//     since the mint is refused);
//  2. runs the pre-flight, which asks the copy questions that cost no
//     transfer (below);
//  3. gets the artifact's chunk index, from disk if a verifying read already
//     made one, otherwise by making it: one read of the copy, hashed chunk by
//     chunk and in whole against the journal, storing a digest per chunk and
//     no content;
//  4. only then returns a reader, and the HTTP layer writes its first header.
//
// The reader (export.VerifiedReader) holds one chunk, checks every chunk
// against the index before releasing any of it, and fails for good at the
// first bad one. A range request opens the copy at its chunk boundary, so a
// resumed download reads what it still needs.
//
// # What the pre-flight proves and does not prove
//
// It proves, before a byte is sent: the artifact has a recorded digest; the
// journal's copy is the one asked for and its medium can be read now (not
// archive-class and unrestored, and, for a remote copy, the provider's own
// checksum does not contradict ours); the file or object exists, is a
// regular file or a stat-able object, and has the recorded size; and a
// verifying read of the whole copy matched the recorded SHA-256 and every
// chunk now has a digest to be held to.
//
// It does not prove the copy will still be intact when the last chunk is
// read: bytes can rot between the preparation read and the stream. That is
// what the per-chunk check is for, and it bounds the loss to the chunks
// already sent (they were good) plus the one that failed (never sent). It
// does not prove the client will stay connected, that the client's disk
// has room, or that a remote provider will keep answering for the duration.
//
// # What the first download of an artifact costs
//
// The preparation read happens once per artifact and is then reused by every
// later download and every resume. For a copy this host holds it is a disk
// read. For a chargeable remote copy it is a second billed read on the first
// download (one to prepare, one to send), which is the price of refusing a
// rotted copy before the client's bandwidth is spent and not after. The mint
// already carries the cost acknowledgement.

// RecoveryValidator is what a download offers a client that wants to resume
// it or check it: a strong validator and the digest the journal records.
// The HTTP layer asks a stream for it with a type assertion so a stream
// that cannot say simply sends neither header.
type RecoveryValidator interface {
	// ETag is the strong validator for the artifact's bytes
	// (export.ETag), the same for every grant, copy and process.
	ETag() string

	// SHA256 is the hex whole-content digest the journal recorded and the
	// stream is checked against.
	SHA256() string
}

// RecoveryFailer reports the first reason a stream stopped being trusted,
// so the HTTP layer can tell a body that ended from a body that was cut.
type RecoveryFailer interface {
	Failure() error
}

// RecoveryPrimer verifies the first chunk a request will send before any
// header is written, so a copy that fails on its first chunk is a refusal
// and not a 200 with a broken body.
type RecoveryPrimer interface {
	Prime(start int64) error
}

var (
	_ RecoveryValidator = (*RecoveryDownload)(nil)
	_ RecoveryFailer    = (*RecoveryDownload)(nil)
	_ RecoveryPrimer    = (*RecoveryDownload)(nil)
)

// rangeSource is the pre-flight and the ranged read of one chosen copy.
type rangeSource struct {
	recoverySource
}

// stat answers, with no transfer, whether the copy is there and how big it
// is.
func (s rangeSource) stat(ctx context.Context) (int64, error) {
	if s.store == nil {
		fi, err := os.Lstat(s.local)
		switch {
		case errors.Is(err, os.ErrNotExist):
			return 0, recoveryErr(RecoveryNotReadable, "the local copy is no longer on this host's disk")
		case err != nil:
			return 0, recoveryErr(RecoveryNotReadable, "the local copy cannot be read: %v", unwrapPathError(err))
		case !fi.Mode().IsRegular():
			return 0, recoveryErr(RecoveryNotReadable, "the local copy is not a regular file, so it is not read")
		}
		return fi.Size(), nil
	}
	info, err := s.store.StatObject(ctx, s.medium, s.key)
	if err != nil {
		if cerr := ctx.Err(); cerr != nil {
			return 0, cerr
		}
		if cat, ok := transport.CategoryOf(err); ok && cat == transport.NotFound {
			return 0, recoveryErr(RecoveryNotReadable, "the copy on %s is no longer there", s.mediumID())
		}
		return 0, recoveryErr(RecoveryNotReadable, "the destination for the copy on %s did not answer, so nothing was started", s.mediumID())
	}
	return info.Size, nil
}

func (s rangeSource) mediumID() string { return s.medium.ID }

// unwrapPathError drops the path from an *os.PathError so a response never
// carries one.
func unwrapPathError(err error) error {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err
	}
	return err
}

// OpenAt implements export.RangeSource.
func (s rangeSource) OpenAt(ctx context.Context, off int64) (io.ReadCloser, error) {
	if s.store == nil {
		rc, err := s.Open(ctx)
		if err != nil {
			return nil, err
		}
		if off > 0 {
			if f, ok := rc.(*os.File); ok {
				if _, err := f.Seek(off, io.SeekStart); err != nil {
					_ = rc.Close()
					return nil, err
				}
			}
		}
		return rc, nil
	}
	if ro, ok := s.store.(transport.RangeOpener); ok {
		return ro.OpenObjectRange(ctx, s.medium, s.key, off)
	}
	// A store that cannot start at an offset is read from its start and the
	// prefix thrown away. Correct, and as wasteful as off is large.
	rc, err := s.store.OpenObject(ctx, s.medium, s.key)
	if err != nil {
		return nil, err
	}
	if off > 0 {
		if _, err := io.CopyN(io.Discard, rc, off); err != nil {
			_ = rc.Close()
			return nil, err
		}
	}
	return rc, nil
}

// indexBuild is one verifying read in progress, shared by everyone who asks
// for the same artifact meanwhile.
type indexBuild struct {
	done chan struct{}
	ix   *export.ChunkIndex
	err  error
}

// downloadIndexes is the host's chunk-index cache and the single-flight in
// front of making one.
type downloadIndexes struct {
	store *export.IndexStore

	mu       sync.Mutex
	building map[string]*indexBuild
}

func (d *downloadIndexes) build(ctx context.Context, key string, fn func() (*export.ChunkIndex, error)) (*export.ChunkIndex, error) {
	for attempt := 0; ; attempt++ {
		d.mu.Lock()
		if d.building == nil {
			d.building = map[string]*indexBuild{}
		}
		if c, ok := d.building[key]; ok {
			d.mu.Unlock()
			select {
			case <-c.done:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
			// The reader we waited on may have been cancelled by its own
			// client, which says nothing about this request.
			if c.err != nil && errors.Is(c.err, context.Canceled) && ctx.Err() == nil && attempt < 2 {
				continue
			}
			return c.ix, c.err
		}
		c := &indexBuild{done: make(chan struct{})}
		d.building[key] = c
		d.mu.Unlock()

		c.ix, c.err = fn()

		d.mu.Lock()
		delete(d.building, key)
		d.mu.Unlock()
		close(c.done)
		return c.ix, c.err
	}
}

// preflightDownload is everything that can be learned about a download
// without sending it. It returns the plan, the source and the chunk index,
// or a coded refusal; it has written nothing to a client.
//
// The preparation read, when one is needed, takes a read slot (the host's
// bound on simultaneous full reads, per destination and overall) for its
// duration. A refusal for want of a slot is transient (RECOVERY_READS_BUSY
// with a Retry-After) and spends neither the grant nor the stream slot.
func (b *BackupService) preflightDownload(ctx context.Context, h *recoveryHost, g export.Grant, attached *export.ChunkIndex, trace *recoveryTrace) (pf downloadPreflight, err error) {
	// The grant already carries the cost acknowledgement: a chargeable copy
	// could not have been minted without it.
	trace.stage(ctx, "resolving_copy")
	plan, err := b.planRecovery(ctx, g.Artifact, g.Copy, true)
	if err != nil {
		return downloadPreflight{}, err
	}
	if plan.resolved.NeedsThaw {
		return downloadPreflight{}, recoveryErr(RecoveryNotReadable, "the copy on %s needs a provider restore before it can be read", g.Copy)
	}
	if err := export.CheckExpect(plan.expect); err != nil {
		return downloadPreflight{}, mapRecoveryError(err)
	}
	st := b.state.Load()
	if err := b.checkProviderChecksum(ctx, st, plan); err != nil {
		return downloadPreflight{}, plan.fail(err)
	}
	raw, err := b.sourceFor(st, plan)
	if err != nil {
		return downloadPreflight{}, plan.fail(err)
	}
	src := rangeSource{recoverySource: raw.(recoverySource)}

	// The copy is there, a regular file or a stat-able object, and the size
	// the journal recorded. Metadata only.
	size, err := src.stat(ctx)
	if err != nil {
		return downloadPreflight{}, plan.fail(err)
	}
	if plan.expect.Size != nil && size != *plan.expect.Size {
		return downloadPreflight{}, plan.fail(&export.IntegrityError{Origin: plan.expect.Origin, Medium: plan.expect.Medium, Kind: export.KindSize})
	}

	key := export.IndexKey(g.Artifact, plan.expect.Hash, recoveryChunkSize)
	if attached != nil && attached.Matches(plan.expect) && attached.Size == size {
		return downloadPreflight{plan: plan, src: src, index: attached}, nil
	}
	if ix, ok := h.indexes.store.Load(key, plan.expect); ok && ix.Size == size {
		return downloadPreflight{plan: plan, src: src, index: ix}, nil
	}

	// The one full read a download can cost is the preparation, and that is
	// what takes a read slot, taken after every cheap refusal above so a
	// request that was going to be refused anyway never queues for one. The
	// streaming that follows takes none: it is paced by the client, can take
	// hours, and is bounded by the host's download-stream ceiling instead. A
	// slot held for the length of a slow download would shut every scrub and
	// recovery on that destination out for as long as the client took.
	ix, err := h.indexes.build(ctx, key, func() (*export.ChunkIndex, error) {
		release, rerr := h.reads.Acquire(plan.expect.Medium)
		if rerr != nil {
			return nil, rerr
		}
		defer release()
		trace.stage(ctx, "reading")
		rc, oerr := src.OpenAt(ctx, 0)
		if oerr != nil {
			return nil, oerr
		}
		defer func() { _ = rc.Close() }()
		built, berr := export.BuildIndex(ctx, rc, plan.expect, recoveryChunkSize)
		if berr != nil {
			return nil, berr
		}
		// BuildIndex reads and hashes in one pass and refuses on a mismatch
		// before it returns, so this stage is entered with the verdict in
		// hand.
		trace.stage(ctx, "verifying")
		// A cache that cannot be written costs the next download another
		// read, not this one.
		if serr := h.indexes.store.Save(key, built); serr != nil {
			b.logger.Error(ctx, "recovery_index_save", serr)
		}
		return built, nil
	})
	if err != nil {
		return downloadPreflight{}, plan.fail(err)
	}
	return downloadPreflight{plan: plan, src: src, index: ix}, nil
}

// downloadPreflight is what a passed pre-flight hands the reader.
type downloadPreflight struct {
	plan  recoveryPlan
	src   rangeSource
	index *export.ChunkIndex
}

// redeemDownload is RedeemRecovery for a download target: pre-flight, then a
// verifying reader. Every request on the grant, the first or a range after
// it, runs the same checks, so a copy that disappears between two ranges is
// a refusal on the second and not a hang.
func (b *BackupService) redeemDownload(ctx context.Context, h *recoveryHost, sess RecoverySession, token string, red export.Redemption, ev recoveryEvent) (RecoveryStream, error) {
	g := red.Grant

	// A download holds a stream slot against the host's ceiling from its
	// first request until the grant is spent. Taken before anything is
	// read, so a refusal has read nothing, and the grant is handed back
	// unspent: the holder can come for it again.
	var releaseStream func()
	if red.First {
		rel, aerr := h.streams.Acquire()
		if aerr != nil {
			h.grants.Revert(token)
			b.auditRecovery(ctx, &ev, aerr)
			return nil, mapRecoveryError(aerr)
		}
		releaseStream = rel
	}

	// One recovery is one trace on the activity feed, started by the first
	// request and carried by the grant for the ranges that follow.
	var (
		attached *export.ChunkIndex
		trace    *recoveryTrace
	)
	if st, ok := red.Attached.(*recoveryDownloadState); ok && st != nil {
		attached, trace = st.index, st.trace
	}
	if red.First {
		trace = b.newRecoveryTrace(ctx, g.Artifact)
	}
	pf, err := b.preflightDownload(ctx, h, g, attached, trace)
	if err != nil {
		b.auditRecovery(ctx, &ev, err)
		if errors.Is(err, budget.ErrOverBudget) {
			// Transient: nobody did anything wrong and nothing was read.
			if red.First {
				releaseStream()
				h.grants.Revert(token)
				trace.fail(ctx, err)
			} else {
				h.grants.Done(token)
			}
			return nil, mapRecoveryError(err)
		}
		// A refusal before the first byte spends the grant: whatever it
		// found is not going to be different on a second try with the same
		// link, and a new one is one click.
		if red.First {
			releaseStream()
			trace.fail(ctx, err)
		}
		b.finishRecoveryDownload(token)
		return nil, mapRecoveryError(err)
	}
	if red.First {
		h.grants.Attach(token, &recoveryDownloadState{index: pf.index, release: releaseStream, trace: trace})
	}
	trace.stage(ctx, "writing_target")
	reader := export.NewVerifiedReader(ctx, pf.src, pf.index, pf.plan.expect.Origin, pf.plan.expect.Medium)
	return &RecoveryDownload{
		name: filepath.Base(g.Artifact), size: pf.index.Size, content: reader, index: pf.index,
		etag: export.ETag(g.Artifact, pf.index.SHA256), trace: trace,
		b: b, token: token, actor: sess.Actor, ev: ev,
	}, nil
}

// ETag implements RecoveryValidator.
func (d *RecoveryDownload) ETag() string { return d.etag }

// SHA256 implements RecoveryValidator.
func (d *RecoveryDownload) SHA256() string { return d.index.SHA256 }

// Failure implements RecoveryFailer.
func (d *RecoveryDownload) Failure() error { return d.content.Err() }

// Prime implements RecoveryPrimer.
func (d *RecoveryDownload) Prime(start int64) error { return d.content.Prime(start) }

// recordVerified writes the end-of-download row: the server's own statement
// of whether the artifact it just finished sending verified, and against
// what. It is written once, when the ranges served add up to the whole
// artifact.
func (d *RecoveryDownload) recordVerified() {
	how := fmt.Sprintf("every chunk served matched its digest in the index built from the journal's SHA-256 (%d chunks of up to %d bytes)", d.index.Count(), d.index.ChunkSize)
	if d.content.WholeVerified() {
		how += "; the whole-content SHA-256 was also computed while streaming and matched before the last chunk was released"
	}
	ev := d.ev
	ev.op = "verified"
	ev.bytes = d.size
	ev.total = d.size
	ev.rng = ""
	ev.note = "sha256 " + d.index.SHA256 + ", " + strconv.FormatInt(d.size, 10) + " bytes: " + how
	d.b.auditRecovery(context.Background(), &ev, nil)
	d.b.recoveryHost().noteVerified(d.ev.artifact, recoveryVerification{
		At: time.Now().UTC(), Copy: d.ev.copy, Bytes: d.size, SHA256: d.index.SHA256, ETag: d.etag,
		WholeStream: d.content.WholeVerified(), Chunks: d.index.Count(),
	})
}

// recordEnd writes the row that ends a download that did not finish, so a
// page can tell the two ways it can stop apart from the feed alone:
//
//   - `recovery failed verification`: a chunk or the whole did not match what
//     the journal recorded (or the copy lost bytes). `bytes` is how many
//     verified bytes this request had sent before it stopped, `total_bytes`
//     the artifact's size, and `error_code` says which copy.
//   - `recovery interrupted`: anything else stopped it, most often the
//     client going away. Same two numbers, `reached` is the byte offset it
//     got to (where a resume would start).
//
// The completed case is `recovery verified`. A client's bad range offset is
// none of the three (Served filters it before this).
func (d *RecoveryDownload) recordEnd(start, written int64, err error) {
	ev := d.ev
	ev.bytes = written
	ev.total = d.size
	ev.rng = ""
	attrs := []slog.Attr{
		slog.String("actor", ev.actor),
		slog.String("route", "GET /api/v1/recoveries/{grant}"),
		slog.String("artifact", ev.artifact),
		slog.String("copy", ev.copy),
		slog.String("target", ev.target),
		slog.Int64("bytes", written),
		slog.Int64("total_bytes", d.size),
		slog.Int64("reached", start+written),
	}
	op, outcome, level := "interrupted", "interrupted", obs.ResultWarn
	if re, ok := AsRecoveryError(mapRecoveryError(err)); ok && (re.Code == RecoveryLocalCopyCorrupt || re.Code == RecoveryRemoteCopyCorrupt) {
		op, outcome, level = "failed verification", "failed_verification", obs.ResultError
		attrs = append(attrs, slog.String("error_code", re.Code))
	}
	attrs = append(attrs, slog.String("operation", "recovery "+op), slog.String("outcome", outcome))
	d.b.logger.Completed(context.Background(), level, obs.EventAPIAction, "recovery "+op, attrs...)
}

// recoveryVerification is what the server remembers about the last download
// of an artifact that ran to the end and verified.
type recoveryVerification struct {
	At          time.Time
	Copy        string
	Bytes       int64
	SHA256      string
	ETag        string
	WholeStream bool
	Chunks      int
}

const maxRememberedVerifications = 256

type verifiedLog struct {
	mu   sync.Mutex
	last map[string]recoveryVerification
}

func (h *recoveryHost) noteVerified(artifact string, v recoveryVerification) {
	h.verified.mu.Lock()
	defer h.verified.mu.Unlock()
	if h.verified.last == nil {
		h.verified.last = map[string]recoveryVerification{}
	}
	if _, ok := h.verified.last[artifact]; !ok && len(h.verified.last) >= maxRememberedVerifications {
		var oldest string
		var at time.Time
		for k, x := range h.verified.last {
			if oldest == "" || x.At.Before(at) {
				oldest, at = k, x.At
			}
		}
		delete(h.verified.last, oldest)
	}
	h.verified.last[artifact] = v
}
