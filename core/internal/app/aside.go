package app

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/lifecycle"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/recovery"
	"github.com/retnd/retnd/core/internal/state"
)

type RetryOptions struct {
	MoveCopyAside bool
}

const AckMoveCopyAside = "move_copy_aside"

const asideDirName = ".aside"

const asideStamp = "20060102T150405Z"

var ErrAsideFileNotFound = errors.New("app: no such file in the backup set's aside directory")

var renameFile = os.Rename

type AsideFile struct {
	Set     model.BackupSetID
	Name    string
	Path    string
	Bytes   int64
	MovedAt time.Time
}

type ownCopyMismatch struct {
	final    string
	found    string
	compared os.FileInfo
}

func asideDir(bs config.BackupSet) string {
	return filepath.Join(bs.LocalPath, asideDirName)
}

func checkAsideDir(dir string) error {
	info, err := os.Lstat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return fmt.Errorf("app: aside: %w", err)
	case !info.IsDir():
		return fmt.Errorf("app: aside: %s is not a directory of its own (%s), so nothing is moved into it, listed from it or removed from it", dir, info.Mode().Type())
	}
	return nil
}

func (s *Service) moveOwnCopyAside(ctx context.Context, rec state.Record, bs config.BackupSet, m ownCopyMismatch, note string) error {
	id := rec.Artifact
	dir := asideDir(bs)
	if err := checkAsideDir(dir); err != nil {
		return err
	}
	current, err := s.Journal.Get(ctx, id)
	if err != nil {
		return fmt.Errorf("app: retry failed ingestion: reading %s again before moving its own copy aside: %w", id, err)
	}
	if cur := lifecycle.State(current.State); cur != lifecycle.Failed {
		return fmt.Errorf("%w: %s is %s now, so the copy compared a moment ago is not moved aside", ErrNotFailed, id, cur)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("app: retry failed ingestion: making %s to move %s's own copy into: %w", dir, id, err)
	}
	info, err := os.Lstat(m.final)
	if err != nil {
		return fmt.Errorf("app: retry failed ingestion: measuring %s before moving it aside: %w", m.final, err)
	}
	if m.compared == nil || !os.SameFile(info, m.compared) || info.Size() != m.compared.Size() || !info.ModTime().Equal(m.compared.ModTime()) {
		return fmt.Errorf("app: retry failed ingestion: %s is not the file that was compared with the source a moment ago, so nothing was moved; retry again to compare what is there now", m.final)
	}
	stamp := s.now().UTC().Format(asideStamp)
	sidecar := recovery.ManifestPath(bs.LocalPath, id.Name)
	moves := [][2]string{{m.final, ""}}
	if _, err := os.Lstat(sidecar); err == nil {
		moves = append(moves, [2]string{sidecar, ""})
	}
	for i := range moves {
		dest, err := freeAsideName(dir, filepath.Base(moves[i][0]), stamp)
		if err != nil {
			return fmt.Errorf("app: retry failed ingestion: %w", err)
		}
		moves[i][1] = dest
	}
	for i, mv := range moves {
		if err := renameFile(mv[0], mv[1]); err != nil {
			for j := i - 1; j >= 0; j-- {
				if back := renameFile(moves[j][1], moves[j][0]); back != nil {
					return fmt.Errorf("app: retry failed ingestion: moving %s aside failed (%v), and putting %s back failed too: %w", mv[0], err, moves[j][0], back)
				}
			}
			return fmt.Errorf("app: retry failed ingestion: moving %s into %s: %w; nothing was moved", mv[0], dir, err)
		}
	}
	s.logger().OwnCopyMovedAside(ctx, id.String(), moves[0][1], info.Size(), rec.LocalHash, m.found, note)
	return nil
}

func freeAsideName(dir, base, stamp string) (string, error) {
	for n := 0; n < 1000; n++ {
		name := base + "." + stamp
		if n > 0 {
			name += "." + strconv.Itoa(n)
		}
		p := filepath.Join(dir, name)
		if _, err := os.Lstat(p); errors.Is(err, fs.ErrNotExist) {
			return p, nil
		} else if err != nil {
			return "", fmt.Errorf("checking %s is free: %w", p, err)
		}
	}
	return "", fmt.Errorf("no free name for %s in %s", base, dir)
}

func (s *Service) ListAsideFiles(ctx context.Context, set model.BackupSetID) ([]AsideFile, error) {
	_, bs, ok := s.backupSetConfigFor(set)
	if !ok {
		return nil, fmt.Errorf("app: aside: %w", unconfiguredSet(set))
	}
	if err := checkAsideDir(asideDir(bs)); err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(asideDir(bs))
	if errors.Is(err, fs.ErrNotExist) {
		return []AsideFile{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("app: aside: reading %s: %w", asideDir(bs), err)
	}
	out := make([]AsideFile, 0, len(entries))
	for _, e := range entries {
		if !e.Type().IsRegular() {
			continue
		}
		info, err := e.Info()
		if err != nil {
			continue
		}
		out = append(out, AsideFile{Set: set, Name: e.Name(), Path: filepath.Join(asideDir(bs), e.Name()), Bytes: info.Size(), MovedAt: movedAt(e.Name(), info.ModTime())})
	}
	return out, nil
}

func movedAt(name string, modTime time.Time) time.Time {
	parts := strings.Split(name, ".")
	for i := len(parts) - 1; i >= 0 && i >= len(parts)-2; i-- {
		if t, err := time.Parse(asideStamp, parts[i]); err == nil {
			return t.UTC()
		}
	}
	return modTime.UTC()
}

func (s *Service) RemoveAsideFile(ctx context.Context, set model.BackupSetID, name string) error {
	_, bs, ok := s.backupSetConfigFor(set)
	if !ok {
		return fmt.Errorf("app: aside: %w", unconfiguredSet(set))
	}
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, "/\\\x00") || filepath.Base(name) != name {
		return fmt.Errorf("%w: %q is not a file name", ErrInvalidAsideName, name)
	}
	if err := checkAsideDir(asideDir(bs)); err != nil {
		return err
	}
	p := filepath.Join(asideDir(bs), name)
	info, err := os.Lstat(p)
	if errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: %s", ErrAsideFileNotFound, name)
	}
	if err != nil {
		return fmt.Errorf("app: aside: %w", err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%w: %s is not a regular file", ErrInvalidAsideName, name)
	}
	if err := os.Remove(p); err != nil {
		return fmt.Errorf("app: aside: removing %s: %w", p, err)
	}
	return nil
}

var ErrInvalidAsideName = errors.New("app: not a file in the backup set's aside directory")
