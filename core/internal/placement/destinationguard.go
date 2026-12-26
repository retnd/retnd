package placement

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"time"

	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/state"
	"github.com/retnd/retnd/core/internal/transport"
)

var (
	ErrDestinationOccupied = errors.New("placement: the destination key is taken by an object this journal has no record of")
	ErrRecentlyRefused     = errors.New("placement: the destination key was refused as occupied a short while ago")
)

const lastWrittenMarker = "object last written at unix "

const (
	occupiedReason  = "the destination key is taken by an object this journal has no record of, so nothing was written and the local copy was kept"
	occupiedBackoff = 6 * time.Hour
	OccupiedAdvice  = "That object may be the only copy of an older backup. Copy it somewhere else (another key, bucket or folder) and check your copy, then delete the original. Keep your copy: the new upload is this artifact, not that older backup. Delete it only when you know you don't need it."
)

type claimKey struct{}

type destinationClaim struct {
	id    string
	fresh bool
}

func newClaimID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", fmt.Errorf("placement: drawing a claim id: %w", err)
	}
	return hex.EncodeToString(b), nil
}

func claimOf(ctx context.Context) destinationClaim {
	c, _ := ctx.Value(claimKey{}).(destinationClaim)
	return c
}

func (e *Engine) guardsDestination(mv state.Move) bool {
	return e.Store != nil && mv.DestinationMedium != config.MediumLocal
}

func (e *Engine) guardDestination(ctx context.Context, mv state.Move) (context.Context, error) {
	if !e.guardsDestination(mv) {
		return ctx, nil
	}
	claimID, _, err := e.Journal.DestinationClaim(ctx, mv.ID)
	if err != nil {
		return ctx, err
	}
	rec, err := e.Journal.Get(ctx, mv.Artifact)
	if err != nil {
		return ctx, err
	}
	medium, _, err := e.resolve(mv.DestinationMedium)
	if err != nil {
		return ctx, err
	}
	info, statErr := e.Store.StatObject(ctx, medium, mv.DestinationKey)
	held := statErr == nil
	if statErr != nil {
		if category, ok := transport.CategoryOf(statErr); !ok || category != transport.NotFound {
			return ctx, fmt.Errorf("placement: asking %q whether %q is free: %w", mv.DestinationMedium, mv.DestinationKey, statErr)
		}
	}
	if held {
		ours := claimID != "" && info.ClaimID == claimID
		if !ours && !journalKnowsKey(rec, mv) {
			same, compared, err := e.occupantIsTheArtifact(ctx, rec, mv, medium, info)
			if err != nil {
				return ctx, err
			}
			if !same {
				note := ""
				if compared {
					note = fmt.Sprintf(" (read back once: different bytes, %s%d)", lastWrittenMarker, info.ModTime)
				}
				return ctx, fmt.Errorf("%w: %q on %q%s", ErrDestinationOccupied, mv.DestinationKey, mv.DestinationMedium, note)
			}
		}
	}
	if claimID == "" {
		if claimID, err = newClaimID(); err != nil {
			return ctx, err
		}
	}
	if err := e.Journal.ClaimDestination(ctx, mv.ID, claimID, e.now()); err != nil {
		return ctx, err
	}
	return context.WithValue(ctx, claimKey{}, destinationClaim{id: claimID, fresh: !held}), nil
}

func (e *Engine) occupantIsTheArtifact(ctx context.Context, rec state.Record, mv state.Move, medium transport.Medium, info transport.ObjectInfo) (same, compared bool, err error) {
	encrypted, err := e.encryptedSet(mv.Artifact.Set)
	if err != nil || encrypted {
		return false, false, err
	}
	src, ok := placementOn(rec, mv.SourceMedium)
	if !ok || src.Size == nil || src.Hash == "" || !strings.EqualFold(src.HashAlg, string(transport.SHA256)) || info.Size != *src.Size {
		return false, false, nil
	}
	earlier, err := e.Journal.MovesForArtifact(ctx, mv.Artifact)
	if err != nil {
		return false, false, err
	}
	seen := fmt.Sprintf("%s%d)", lastWrittenMarker, info.ModTime)
	for _, m := range earlier {
		if m.DestinationMedium == mv.DestinationMedium && m.Phase == state.MoveAbandoned && IsOccupiedReason(m.Error) && strings.Contains(m.Error, seen) {
			return false, false, nil
		}
	}
	rc, err := e.Store.OpenObject(ctx, medium, mv.DestinationKey)
	if err != nil {
		return false, false, fmt.Errorf("placement: reading back the object at %q on %q to compare it with %s: %w", mv.DestinationKey, mv.DestinationMedium, mv.Artifact, err)
	}
	defer rc.Close()
	h := sha256.New()
	if _, err := io.Copy(h, rc); err != nil {
		return false, false, fmt.Errorf("placement: reading back the object at %q on %q to compare it with %s: %w", mv.DestinationKey, mv.DestinationMedium, mv.Artifact, err)
	}
	return strings.EqualFold(hex.EncodeToString(h.Sum(nil)), src.Hash), true, nil
}

func journalKnowsKey(rec state.Record, mv state.Move) bool {
	for _, p := range rec.Placements {
		if p.Medium == mv.DestinationMedium && p.Location == mv.DestinationKey && p.Status != state.PlacementGone {
			return true
		}
	}
	return false
}

func (e *Engine) uploadOptions(ctx context.Context) transport.UploadOptions {
	c := claimOf(ctx)
	return transport.UploadOptions{OnlyIfAbsent: c.fresh, ClaimID: c.id}
}

func lostTheKeyToAnotherWriter(ctx context.Context, err error) bool {
	if err == nil {
		return false
	}
	if !claimOf(ctx).fresh {
		return false
	}
	category, ok := transport.CategoryOf(err)
	return ok && category == transport.Conflict
}

func (e *Engine) refuseOccupied(ctx context.Context, mv state.Move, cause error) (state.Move, error) {
	if err := e.Journal.ReleaseDestination(ctx, mv.ID); err != nil {
		return mv, fmt.Errorf("%w (and the claim on the key could not be released: %v)", cause, err)
	}
	detail := fmt.Sprintf("%q on %q", mv.DestinationKey, mv.DestinationMedium)
	if errors.Is(cause, ErrDestinationOccupied) {
		detail = strings.TrimPrefix(cause.Error(), ErrDestinationOccupied.Error()+": ")
	}
	return e.abandon(ctx, mv, fmt.Sprintf("%s: %s. %s Or leave it where it is and keep this copy local only. The engine asks again after %s", occupiedReason, detail, OccupiedAdvice, occupiedBackoff))
}

func (e *Engine) refusedOccupiedRecently(ctx context.Context, p Plan) (string, bool, error) {
	moves, err := e.Journal.MovesForArtifact(ctx, p.Artifact)
	if err != nil {
		return "", false, err
	}
	now := e.now()
	for _, mv := range moves {
		if mv.DestinationMedium == p.DestinationMedium && mv.Phase == state.MoveAbandoned && IsOccupiedReason(mv.Error) && now.Sub(mv.UpdatedAt) < occupiedBackoff {
			return mv.Error, true, nil
		}
	}
	return "", false, nil
}

const OccupiedReasonPrefix = occupiedReason

func IsOccupiedReason(reason string) bool {
	return strings.HasPrefix(reason, occupiedReason)
}

type Refusal struct {
	Medium   string
	Since    time.Time
	Reason   string
	NextStep string
}

func RefusalsFor(rec state.Record, moves []state.Move) []Refusal {
	latest := map[string]int{}
	for i, mv := range moves {
		latest[mv.DestinationMedium] = i
	}
	var out []Refusal
	for medium, i := range latest {
		last := moves[i]
		if last.Phase != state.MoveAbandoned || !IsOccupiedReason(last.Error) || hasActiveCopyOn(rec, medium) {
			continue
		}
		since := last.CreatedAt
		for j := i - 1; j >= 0; j-- {
			if moves[j].DestinationMedium != medium {
				continue
			}
			if moves[j].Phase != state.MoveAbandoned || !IsOccupiedReason(moves[j].Error) {
				break
			}
			since = moves[j].CreatedAt
		}
		out = append(out, Refusal{Medium: medium, Since: since, Reason: last.Error, NextStep: OccupiedAdvice})
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Medium < out[b].Medium })
	return out
}

func hasActiveCopyOn(rec state.Record, medium string) bool {
	for _, p := range rec.Placements {
		if p.Medium == medium && p.Status == state.PlacementActive {
			return true
		}
	}
	return false
}
