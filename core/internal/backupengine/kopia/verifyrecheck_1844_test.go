package kopia_test

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/model"
)

func TestABlipThatIsOverBeforeTheRecheckIsReadAgainAndCountsAsGood_1844(t *testing.T) {
	for back := 2; back <= 6; back++ {
		f := newVerifyFixture(t)
		dir := repoDir(t, f.loc)
		away := filepath.Join(filepath.Dir(dir), "away-1844b")
		var mu sync.Mutex
		n := 0
		report, err := f.repo.Verify(context.Background(), f.snapshot.ID, backupengine.VerifyRequest{Level: model.LevelContentFull, Pace: func(context.Context, int) error {
			mu.Lock()
			defer mu.Unlock()
			n++
			if n == 1 {
				_ = os.Rename(dir, away)
			}
			if n == back {
				_ = os.Rename(away, dir)
			}
			return nil
		}})
		if n < back {
			_ = os.Rename(away, dir)
		}
		if len(report.Errors) > 0 && !errors.Is(err, backupengine.ErrReadStopped) {
			t.Errorf("back at pace call %d: a blip came out as damage: %v", back, report.Errors[0])
		}
	}
}

func TestFilesThatFailedOnTheFirstReadAreReadOnceMoreAndCountAsGoodWhenClean_1844(t *testing.T) {
	var rechecked int64
	for slice := 0; slice < 8; slice++ {
		f := newVerifyFixture(t)
		dir := repoDir(t, f.loc)
		var pack string
		var size int64
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			if info, ierr := d.Info(); ierr == nil && info.Size() > size {
				pack, size = path, info.Size()
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		original, err := os.ReadFile(pack)
		if err != nil {
			t.Fatal(err)
		}
		damaged := append([]byte(nil), original...)
		at := int(size) * slice / 8
		for i := at; i < min(at+4096, len(damaged)); i++ {
			damaged[i] ^= 0xff
		}
		if err := os.WriteFile(pack, damaged, 0o600); err != nil {
			t.Fatal(err)
		}
		var once sync.Once
		report, verr := f.repo.Verify(context.Background(), f.snapshot.ID, backupengine.VerifyRequest{Level: model.LevelContentFull, Pace: func(context.Context, int) error {
			once.Do(func() {
				if werr := os.WriteFile(pack, original, 0o600); werr != nil {
					t.Error(werr)
				}
			})
			return nil
		}})
		if verr != nil || len(report.Errors) > 0 {
			t.Errorf("slice %d: err %v findings %v, want the second read to come back clean and the read to count as good", slice, verr, report.Errors)
		}
		rechecked += report.FilesRechecked
	}
	if rechecked == 0 {
		t.Errorf("no file was read a second time in any of the runs, so the re-read was never exercised")
	}
}
