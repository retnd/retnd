package kopia_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kopia/kopia/repo/object"

	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/backupengine/kopia"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/snapshotretention"
)

func flakyByContent1844() func(object.ID, object.Reader) error {
	var mu sync.Mutex
	seen := map[string]bool{}
	return func(id object.ID, r object.Reader) error {
		if strings.HasPrefix(id.String(), "k") {
			return nil
		}
		b, err := io.ReadAll(r)
		if err != nil {
			return err
		}
		if strings.HasPrefix(string(b), "DAMAGED") {
			return errors.New("checksum mismatch, for good")
		}
		mu.Lock()
		defer mu.Unlock()
		if strings.HasPrefix(string(b), "ONCE") && !seen[id.String()] {
			seen[id.String()] = true
			return errors.New("i/o timeout, once")
		}
		return nil
	}
}

func TestAWalkCutShortByTheErrorBudgetIsNeverAGoodRead_1844(t *testing.T) {
	t.Run("transient only", func(t *testing.T) { cutShort1844(t, false) })
	t.Run("ten damaged files", func(t *testing.T) { cutShort1844(t, true) })
}

func cutShort1844(t *testing.T, withDamage bool) {
	t.Helper()
	const files = 3000
	f := newFixtureOfTree(t, func(src string) (int64, int64) {
		var total int64
		for i := range files {
			body := fmt.Sprintf("ONCE %d", i)
			if withDamage && i >= 1500 && i < 1510 {
				body = fmt.Sprintf("DAMAGED %d", i)
			}
			mustWrite(t, filepath.Join(src, fmt.Sprintf("f-%05d", i)), []byte(body))
			total += int64(len(body))
		}
		return files, total
	})
	kopia.FlakyObjects1844(f.repo, flakyByContent1844())
	report, err := f.repo.Verify(context.Background(), f.snapshot.ID, backupengine.VerifyRequest{Level: model.LevelContentFull})
	outcome, why := snapshotretention.ClassifyRead(report, err)
	t.Logf("outcome %s why %q level %q files read %d of %d findings %d", outcome, why, report.Level, report.FilesVerified, files, len(report.Errors))
	if outcome == snapshotretention.ReadGood {
		t.Errorf("a walk that stopped at its error budget came out as a good full read after %d of %d files", report.FilesVerified, files)
	}
}

func TestAFileThatFailsEveryReadIsNeverClearedByAnotherFileWithTheSameEnding_1844(t *testing.T) {
	f := newFixtureOfTree(t, func(src string) (int64, int64) {
		mustWrite(t, filepath.Join(src, "my report.pdf"), []byte("DAMAGED"))
		mustWrite(t, filepath.Join(src, "report.pdf"), []byte("ONCE"))
		mustWrite(t, filepath.Join(src, "other.bin"), []byte("fine"))
		return 3, 15
	})
	kopia.FlakyObjects1844(f.repo, flakyByContent1844())
	report, err := f.repo.Verify(context.Background(), f.snapshot.ID, backupengine.VerifyRequest{Level: model.LevelContentFull})
	outcome, why := snapshotretention.ClassifyRead(report, err)
	t.Logf("outcome %s why %q files read %d findings %v", outcome, why, report.FilesVerified, report.Errors)
	if outcome == snapshotretention.ReadGood {
		t.Error("'my report.pdf' fails every read and the snapshot still came out as good")
	}
}

func TestARepositoryThatGoesOfflineDuringTheReadIsNotDamage_1844(t *testing.T) {
	f := newVerifyFixture(t)
	dir := repoDir(t, f.loc)
	away := filepath.Join(filepath.Dir(dir), "away-1844r3")
	var once sync.Once
	report, err := f.repo.Verify(context.Background(), f.snapshot.ID, backupengine.VerifyRequest{Level: model.LevelContentFull, Pace: func(context.Context, int) error {
		once.Do(func() { _ = os.Rename(dir, away) })
		return nil
	}})
	_ = os.Rename(away, dir)
	outcome, why := snapshotretention.ClassifyRead(report, err)
	t.Logf("outcome %s why %q stopped %v", outcome, why, errors.Is(err, backupengine.ErrReadStopped))
	if outcome == snapshotretention.ReadBad {
		t.Error("a repository that went offline during the read is recorded as damage")
	}
}
