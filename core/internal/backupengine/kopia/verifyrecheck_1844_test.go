package kopia_test

import (
	"context"
	"errors"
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

func TestAFileThatFailedIsReadOnceMoreBeforeItCountsAsDamage_1844(t *testing.T) {
	f := newVerifyFixture(t)
	dir := repoDir(t, f.loc)
	away := filepath.Join(filepath.Dir(dir), "away-1844c")
	var mu sync.Mutex
	calls := 0
	report, err := f.repo.Verify(context.Background(), f.snapshot.ID, backupengine.VerifyRequest{Level: model.LevelContentFull, Pace: func(context.Context, int) error {
		mu.Lock()
		defer mu.Unlock()
		calls++
		if calls == 1 {
			_ = os.Rename(dir, away)
		}
		if calls == 2 {
			_ = os.Rename(away, dir)
		}
		return nil
	}})
	if _, statErr := os.Stat(away); statErr == nil {
		_ = os.Rename(away, dir)
	}

	if err != nil || len(report.Errors) > 0 {
		t.Errorf("err %v findings %v, want the second read of the failed files to come back clean and the read to count as good", err, report.Errors)
	}
	if report.FilesRechecked == 0 {
		t.Errorf("report %+v, want the report to say that files were read a second time", report)
	}
}
