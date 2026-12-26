package service

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/retnd/retnd/core/internal/state"
)

const (
	retainedCopyCap          = 5
	retainedCopyPrefix       = "pre-migration-"
	retainedManifestName     = "MANIFEST"
	retainedTimeLayout       = "20060102T150405Z"
	retainedMinHeadroomBytes = 1 << 20
	retainedMaxSequence      = 99
)

var retainedCopyPattern = regexp.MustCompile(`^pre-migration-(\d{8}T\d{6}Z)-schema(\d+)(?:-(\d+))?$`)

// premigrationFreeBytes reports how many bytes a process without special
// privileges can still write under dir, and whether that is known at all.
// It is a variable so the tests can stand in for a full disk.
var premigrationFreeBytes = freeBytesUnder

type migrationCopy struct {
	Path    string
	Problem string
}

func retainPreMigrationCopy(ctx context.Context, dbPath string, schemaBefore int, snap *sqliteSnapshot) migrationCopy {
	if !snap.existed[dbPath] {
		return migrationCopy{}
	}
	dir := filepath.Dir(dbPath)
	sweepStalePartialCopies(ctx, dir)

	var total int64
	for _, p := range snap.paths {
		if snap.existed[p] && !strings.HasSuffix(p, shmSuffix) {
			total += int64(len(snap.content[p]))
		}
	}
	headroom := max(uint64(retainedMinHeadroomBytes), uint64(total))
	if free, known := premigrationFreeBytes(dir); known && uint64(total)+headroom > free {
		slog.WarnContext(ctx, "the migration is refused: not enough free space beside the journal for a pre-migration copy of it",
			"state_dir", dir, "needed_bytes", uint64(total)+headroom, "free_bytes", free)
		return migrationCopy{Problem: fmt.Sprintf("there was not enough free space beside the journal in %s to keep a copy (%d bytes needed, %d free)", dir, uint64(total)+headroom, free)}
	}

	final, err := writeRetainedCopy(ctx, dir, dbPath, schemaBefore, snap, time.Now().UTC())
	if err != nil {
		slog.WarnContext(ctx, "the migration is refused: the pre-migration copy of the journal could not be written", "error", err)
		return migrationCopy{Problem: fmt.Sprintf("the copy could not be written in %s: %v", dir, err)}
	}
	slog.InfoContext(ctx, "kept a copy of the journal as it was before the migration",
		"path", final, "schema_before", schemaBefore, "bytes", total)

	return migrationCopy{Path: final}
}

func (c migrationCopy) pruneOthers(ctx context.Context) {
	if c.Path != "" {
		pruneRetainedCopies(ctx, filepath.Dir(c.Path), filepath.Base(c.Path))
	}
}

func (c migrationCopy) discard(ctx context.Context) {
	if c.Path == "" {
		return
	}
	if err := removeCopy(c.Path); err != nil {
		slog.WarnContext(ctx, "the pre-migration copy of a migration that did not happen could not be removed", "path", c.Path, "error", err)
		return
	}
	slog.InfoContext(ctx, "removed the pre-migration copy of a migration that did not happen", "path", c.Path)
}

var removeCopy = os.RemoveAll

var partialCopyPattern = regexp.MustCompile(`^\.pre-migration-(verify-)?\d+$`)

// sweepStalePartialCopies removes the dot-directories writeRetainedCopy leaves
// when a process dies between making one and renaming it into place. Each holds
// a full journal and nothing else would ever clean it. We hold the exclusive
// journal lock and the startup lock, so no other start is writing one, which is
// what makes every match stale. Only a real directory (never a symlink) with the
// exact name MkdirTemp gives is touched, and each removal is logged.
func sweepStalePartialCopies(ctx context.Context, dir string) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if !partialCopyPattern.MatchString(e.Name()) || !e.IsDir() {
			continue
		}
		path := filepath.Join(dir, e.Name())
		if err := os.RemoveAll(path); err != nil {
			slog.WarnContext(ctx, "a stale half-written pre-migration copy could not be removed", "path", path, "error", err)
			continue
		}
		slog.WarnContext(ctx, "removed a half-written pre-migration copy left by an interrupted start", "path", path)
	}
}

func writeRetainedCopy(ctx context.Context, dir, dbPath string, schemaBefore int, snap *sqliteSnapshot, now time.Time) (string, error) {
	partial, err := os.MkdirTemp(dir, ".pre-migration-*")
	if err != nil {
		return "", fmt.Errorf("creating the copy directory in %s: %w", dir, err)
	}
	done := false
	defer func() {
		if !done {
			_ = os.RemoveAll(partial)
		}
	}()
	if err := os.Chmod(partial, 0o700); err != nil {
		return "", err
	}

	for _, p := range snap.paths {
		if !snap.existed[p] || strings.HasSuffix(p, shmSuffix) {
			continue
		}
		if err := writeSyncedFile(filepath.Join(partial, filepath.Base(p)), snap.content[p]); err != nil {
			return "", fmt.Errorf("writing %s: %w", filepath.Base(p), err)
		}
	}
	if err := verifyRetainedCopy(ctx, dir, partial, filepath.Base(dbPath)); err != nil {
		return "", err
	}
	manifest := fmt.Sprintf(`This is a copy of the journal as it was before a migration ran, kept by the engine.

taken:          %s
schema_before:  %d
files:          %s

The engine never reads this directory. To go back to the build that held this
schema, follow runbook 6 in docs/incremental-runbooks.md: it swaps these files
in and runs "retnd catalog rebuild" with the older build before its first start.
"Rolling back a release that carried a migration" in docs/install.md alone skips
that rebuild, and every file backed up since the migration then fails under the
older build. Leave state.db-shm out; SQLite rebuilds it.
`, now.Format(time.RFC3339), schemaBefore, strings.Join(retainedFileNames(snap), ", "))
	if err := writeSyncedFile(filepath.Join(partial, retainedManifestName), []byte(manifest)); err != nil {
		return "", fmt.Errorf("writing the manifest: %w", err)
	}
	if err := fsyncDir(partial); err != nil {
		return "", err
	}

	base := fmt.Sprintf("%s%s-schema%d", retainedCopyPrefix, now.Format(retainedTimeLayout), schemaBefore)
	for seq := 1; seq <= retainedMaxSequence; seq++ {
		name := base
		if seq > 1 {
			name = base + "-" + strconv.Itoa(seq)
		}
		final := filepath.Join(dir, name)
		if _, err := os.Lstat(final); err == nil {
			continue
		}
		if err := os.Rename(partial, final); err != nil {
			return "", err
		}
		done = true
		_ = fsyncDir(dir)
		return final, nil
	}
	return "", errors.New("no free name for the copy directory")
}

func verifyRetainedCopy(ctx context.Context, dir, partial, journalName string) error {
	scratch, err := os.MkdirTemp(dir, ".pre-migration-verify-*")
	if err != nil {
		return fmt.Errorf("making a place to check the copy in %s: %w", dir, err)
	}
	defer os.RemoveAll(scratch)
	entries, err := os.ReadDir(partial)
	if err != nil {
		return err
	}
	for _, e := range entries {
		if err := linkOrCopy(filepath.Join(partial, e.Name()), filepath.Join(scratch, e.Name())); err != nil {
			return fmt.Errorf("reading back %s: %w", e.Name(), err)
		}
	}
	if err := state.IntegrityCheck(ctx, filepath.Join(scratch, journalName)); err != nil {
		return fmt.Errorf("the copy does not open as a sound journal: %w", err)
	}
	return nil
}

func linkOrCopy(src, dst string) error {
	if err := os.Link(src, dst); err == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

func retainedFileNames(snap *sqliteSnapshot) []string {
	var names []string
	for _, p := range snap.paths {
		if snap.existed[p] && !strings.HasSuffix(p, shmSuffix) {
			names = append(names, filepath.Base(p))
		}
	}
	return names
}

// writeSyncedFile creates path exclusively with mode 0600, writes content,
// fsyncs it, and checks what landed against what was meant to.
func writeSyncedFile(path string, content []byte) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(content); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	fi, err := os.Stat(path)
	if err != nil {
		return err
	}
	if fi.Size() != int64(len(content)) {
		return fmt.Errorf("%s is %d bytes after the write, want %d", path, fi.Size(), len(content))
	}
	return nil
}

type retainedCopy struct {
	name   string
	taken  string
	seq    int
	schema int
}

// pruneRetainedCopies removes the oldest engine-made copies beyond the cap.
// keep is the copy just written and is never removed.
func pruneRetainedCopies(ctx context.Context, dir, keep string) {
	latest, err := state.LatestSchemaVersion()
	if err != nil {
		slog.WarnContext(ctx, "pre-migration copies were not pruned", "error", err)
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		slog.WarnContext(ctx, "pre-migration copies were not pruned", "error", err)
		return
	}
	var ours []retainedCopy
	for _, e := range entries {
		m := retainedCopyPattern.FindStringSubmatch(e.Name())
		if m == nil || !e.IsDir() {
			continue
		}
		if fi, err := os.Lstat(filepath.Join(dir, e.Name(), retainedManifestName)); err != nil || !fi.Mode().IsRegular() {
			continue
		}
		schema, _ := strconv.Atoi(m[2])
		if schema > latest {
			continue
		}
		seq := 1
		if m[3] != "" {
			seq, _ = strconv.Atoi(m[3])
		}
		ours = append(ours, retainedCopy{name: e.Name(), taken: m[1], seq: seq, schema: schema})
	}
	sort.Slice(ours, func(i, j int) bool {
		if ours[i].taken != ours[j].taken {
			return ours[i].taken < ours[j].taken
		}
		return ours[i].seq < ours[j].seq
	})
	newest := make(map[int]string, len(ours))
	for _, c := range ours {
		newest[c.schema] = c.name
	}
	remaining := len(ours)
	for _, oldest := range ours {
		if remaining <= retainedCopyCap {
			break
		}
		if oldest.name == keep || newest[oldest.schema] == oldest.name {
			continue
		}
		path := filepath.Join(dir, oldest.name)
		if err := os.RemoveAll(path); err != nil {
			slog.WarnContext(ctx, "an old pre-migration copy could not be removed", "path", path, "error", err)
			return
		}
		slog.WarnContext(ctx, "removed the oldest pre-migration copy of the journal, past the cap",
			"path", path, "cap", retainedCopyCap)
		remaining--
	}
}
