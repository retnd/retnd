package revalidate

import (
	"context"
	"crypto/sha256"
	"encoding"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"hash"
	"io"
	"time"

	"github.com/retnd/retnd/core/internal/localread"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/state"
)

const cursorSaveEvery = 256 << 20

const (
	stoppedByBudget = "the day's read budget ran out"
	stoppedByLease  = "the copy's lease ran out at the paced read rate"
)

const cursorStartTag = "ts2"

type localHashResult struct {
	sum        string
	read       int64
	complete   bool
	stoppedBy  string
	resumedAt  int64
	startedAt  time.Time
	createdGen int64
}

func packCursor(startedAt time.Time, mismatchSeen bool, hashState []byte) []byte {
	out := append([]byte(cursorStartTag), make([]byte, 9)...)
	var nanos uint64
	if !startedAt.IsZero() {
		nanos = uint64(startedAt.UnixNano())
	}
	binary.BigEndian.PutUint64(out[len(cursorStartTag):], nanos)
	if mismatchSeen {
		out[len(out)-1] = 1
	}
	return append(out, hashState...)
}

func unpackCursor(saved []byte) (startedAt time.Time, mismatchSeen bool, hashState []byte) {
	head := len(cursorStartTag) + 9
	if len(saved) < head || string(saved[:len(cursorStartTag)]) != cursorStartTag {
		return time.Time{}, false, saved
	}
	if nanos := binary.BigEndian.Uint64(saved[len(cursorStartTag) : head-1]); nanos != 0 {
		startedAt = time.Unix(0, int64(nanos)).UTC()
	}
	return startedAt, saved[head-1] == 1, saved[head:]
}

func mismatchSeen(row state.LocalContentCheck, hadRow bool, current state.FileIdentity) bool {
	if !hadRow || row.CursorIdentity == nil || !row.CursorIdentity.Same(current) {
		return false
	}
	_, seen, _ := unpackCursor(row.CursorState)
	return seen
}

func resumeHash(row state.LocalContentCheck, hadRow bool, current state.FileIdentity) (hash.Hash, int64, time.Time) {
	fresh := sha256.New()
	if !hadRow || row.CursorOffset <= 0 || row.CursorIdentity == nil || !row.CursorIdentity.Same(current) || row.CursorOffset > current.Size {
		return fresh, 0, time.Time{}
	}
	startedAt, _, hashState := unpackCursor(row.CursorState)
	restored := sha256.New()
	if err := restored.(encoding.BinaryUnmarshaler).UnmarshalBinary(hashState); err != nil {
		return fresh, 0, time.Time{}
	}
	return restored, row.CursorOffset, startedAt
}

func hashLocalCopy(ctx context.Context, deps Deps, a model.ArtifactID, path string, identity state.FileIdentity, row state.LocalContentCheck, hadRow bool, baseAlg, baseHash string) (result localHashResult, err error) {
	readCtx, stopRead := context.WithTimeout(ctx, deps.Bounds.withDefaults().LeaseTTL)
	defer stopRead()
	f, err := deps.Reads.Open(readCtx, localread.OpScrub, path)
	if err != nil {
		return localHashResult{}, err
	}
	defer f.Close()

	h, offset, startedAt := resumeHash(row, hadRow, identity)
	resumedAt := offset
	suspect := mismatchSeen(row, hadRow, identity)
	if startedAt.IsZero() {
		startedAt = deps.now()
	}
	var createdGen int64
	defer func() {
		result.resumedAt, result.startedAt, result.createdGen = resumedAt, startedAt, createdGen
	}()
	if offset > 0 {
		if _, err := f.Seek(offset, io.SeekStart); err != nil {
			return localHashResult{}, err
		}
	}

	var read, sinceSave int64
	save := func() {
		checks, ok := deps.Journal.(localChecks)
		if !ok || read == 0 {
			return
		}
		saved, merr := h.(encoding.BinaryMarshaler).MarshalBinary()
		if merr != nil {
			return
		}
		sctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		if !hadRow {
			err := checks.RecordLocalContentCheck(sctx, state.LocalContentCheck{
				Artifact: a, Path: path, Identity: identity, HashAlg: baseAlg, Hash: baseHash,
			})
			if err != nil && !errors.Is(err, state.ErrLocalCheckSuperseded) {
				return
			}
			hadRow = true
			if fresh, found, rerr := checks.LocalContentCheck(sctx, a, path); rerr == nil && found && err == nil {
				createdGen = fresh.Generation
			}
		}
		_ = checks.SaveScrubCursor(sctx, a, path, offset+read, packCursor(startedAt, suspect, saved), identity)
	}
	stop := func(why string) (localHashResult, error) {
		save()
		return localHashResult{read: read, stoppedBy: why}, nil
	}

	reserve := deps.Budget.Reserve
	if deps.capChanged && row.ChangedAt != nil {
		reserve = deps.Budget.ReserveChanged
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
		granted, err := reserve(ctx, deps.now(), min(budgetChunk, identity.Size-offset-read))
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
	return localHashResult{sum: hex.EncodeToString(h.Sum(nil)), read: read, complete: true}, nil
}
