package revalidate

import (
	"context"
	"crypto/sha256"
	"encoding"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"time"

	"github.com/retnd/retnd/core/internal/localread"
	"github.com/retnd/retnd/core/internal/model"
)

const cursorSaveEvery = 256 << 20

type FileID struct {
	Dev, Inode             uint64
	Size, MtimeNS, CtimeNS int64
}

func (a FileID) Same(b FileID) bool {
	if a.Size != b.Size || a.MtimeNS != b.MtimeNS {
		return false
	}
	if a.Inode != 0 && b.Inode != 0 && (a.Dev != b.Dev || a.Inode != b.Inode) {
		return false
	}
	if a.CtimeNS != 0 && b.CtimeNS != 0 && a.CtimeNS != b.CtimeNS {
		return false
	}
	return true
}

type ScrubCursor struct {
	Offset    int64
	HashState []byte
	Identity  FileID
}

type ScrubCursors interface {
	LoadScrubCursor(ctx context.Context, a model.ArtifactID, path string) (ScrubCursor, bool, error)
	SaveScrubCursor(ctx context.Context, a model.ArtifactID, path string, c ScrubCursor) error
	DropScrubCursor(ctx context.Context, a model.ArtifactID, path string) error
	ChangedCopy(ctx context.Context, a model.ArtifactID, path string) (bool, error)
}

func resumeHash(ctx context.Context, cursors ScrubCursors, a model.ArtifactID, path string, current FileID) (hash.Hash, int64) {
	h := sha256.New()
	if cursors == nil {
		return h, 0
	}
	c, ok, err := cursors.LoadScrubCursor(ctx, a, path)
	if err != nil || !ok {
		return h, 0
	}
	if c.Offset <= 0 || c.Offset > current.Size || !c.Identity.Same(current) {
		_ = cursors.DropScrubCursor(ctx, a, path)
		return h, 0
	}
	restored := sha256.New()
	if err := restored.(encoding.BinaryUnmarshaler).UnmarshalBinary(c.HashState); err != nil {
		_ = cursors.DropScrubCursor(ctx, a, path)
		return h, 0
	}
	return restored, c.Offset
}

type localHashResult struct {
	sum       string
	read      int64
	complete  bool
	stoppedBy string
}

const (
	stoppedByBudget = "the day's read budget ran out"
	stoppedByLease  = "the copy's lease ran out at the paced read rate"
)

func hashLocalCopy(ctx context.Context, deps Deps, a model.ArtifactID, path string) (localHashResult, error) {
	info, err := deps.Reads.Stat(path)
	if err != nil {
		return localHashResult{}, err
	}
	identity := fileIDOf(info)

	readCtx, stopRead := context.WithTimeout(ctx, deps.Bounds.withDefaults().LeaseTTL)
	defer stopRead()
	f, err := deps.Reads.Open(readCtx, localread.OpScrub, path)
	if err != nil {
		return localHashResult{}, err
	}
	defer f.Close()

	h, offset := resumeHash(ctx, deps.Cursors, a, path, identity)
	if offset > 0 {
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			return localHashResult{}, err
		}
	}

	var read, sinceSave int64
	save := func() {
		if deps.Cursors == nil {
			return
		}
		saved, merr := h.(encoding.BinaryMarshaler).MarshalBinary()
		if merr != nil {
			return
		}
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		_ = deps.Cursors.SaveScrubCursor(sctx, a, path, ScrubCursor{Offset: offset + read, HashState: saved, Identity: identity})
	}
	stop := func(why string) (localHashResult, error) {
		save()
		return localHashResult{read: read, stoppedBy: why}, nil
	}

	buf := make([]byte, 256<<10)
	endOfFile := false
	for !endOfFile && offset+read < identity.Size {
		if ctx.Err() != nil {
			save()
			return localHashResult{read: read}, ctx.Err()
		}
		if readCtx.Err() != nil {
			return stop(stoppedByLease)
		}
		granted, err := deps.Budget.Reserve(ctx, deps.now(), min(budgetChunk, identity.Size-offset-read))
		if err != nil {
			save()
			return localHashResult{read: read}, err
		}
		if granted == 0 {
			return stop(stoppedByBudget)
		}
		for granted > 0 {
			n, rerr := f.Read(buf[:min(int64(len(buf)), granted)])
			h.Write(buf[:n])
			read += int64(n)
			sinceSave += int64(n)
			granted -= int64(n)
			if rerr == nil {
				continue
			}
			switch {
			case errors.Is(rerr, io.EOF):
				endOfFile = true
			case ctx.Err() != nil:
				save()
				return localHashResult{read: read}, ctx.Err()
			case errors.Is(rerr, localread.ErrWouldOutlastDeadline), readCtx.Err() != nil:
				return stop(stoppedByLease)
			default:
				save()
				return localHashResult{read: read}, rerr
			}
			break
		}
		if sinceSave >= cursorSaveEvery {
			save()
			sinceSave = 0
		}
	}

	if deps.Cursors != nil {
		_ = deps.Cursors.DropScrubCursor(context.WithoutCancel(ctx), a, path)
	}
	return localHashResult{sum: hex.EncodeToString(h.Sum(nil)), read: read, complete: true}, nil
}
