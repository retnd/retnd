package source

import (
	"context"
	"errors"
	"strings"

	"github.com/retnd/retnd/core/internal/sourceconsistency"
	"github.com/retnd/retnd/core/internal/transport"
)

var errCountedEnough = errors.New("source: counted past the bound")

func (a *Adapter) CountEntries(ctx context.Context, src transport.Source, stopAfter int64) (int64, error) {
	lookup := a.deps.Profiles
	if lookup == nil {
		lookup = ProfileFor
	}

	profile, err := lookup(src.Type)
	if err != nil {
		return 0, err
	}

	if err := profile.Enumerable(); err != nil {
		return 0, err
	}

	if a.deps.Enumerator == nil {
		return 0, ErrNoEnumerator
	}

	excluded := profile.ExcludeMatcher(src.ExcludePaths)
	previous := ""

	var total int64

	err = a.deps.Enumerator.Enumerate(ctx, src, transport.EnumerateOptions{
		ChunkEntries:     a.opts.ChunkEntries,
		ReportNonRegular: true,
	}, func(art transport.RemoteArtifact) error {
		safe, err := SafeRelPath(art.Path)
		if err != nil || excluded(safe) {
			return nil //nolint:nilerr // the snapshot refuses this one entry too and carries on.
		}

		kind := KindOf(art.Kind)
		if kind != sourceconsistency.KindRegular && (kind != sourceconsistency.KindSymlink || a.opts.Symlinks != SymlinkPreserve) {
			return nil
		}

		parent := parentDir(safe)
		total += 1 + directoriesEntered(previous, parent)
		previous = parent

		if total > stopAfter {
			return errCountedEnough
		}

		return nil
	})
	if errors.Is(err, errCountedEnough) {
		return stopAfter + 1, nil
	}

	return total, err //nolint:wrapcheck // the enumerator classifies its own errors; re-wrapping loses the category.
}

func directoriesEntered(from, to string) int64 {
	if to == "" {
		return 0
	}

	left, entered := strings.Split(from, "/"), strings.Split(to, "/")
	shared := 0

	for shared < min(len(left), len(entered)) && left[shared] == entered[shared] {
		shared++
	}

	return int64(len(entered) - shared)
}
