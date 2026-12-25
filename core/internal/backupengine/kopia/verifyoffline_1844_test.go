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

func TestAFullVerificationOfARepositoryThatGoesOfflineIsStoppedAndNotDamage_1844(t *testing.T) {
	f := newVerifyFixture(t)
	dir := repoDir(t, f.loc)
	away := filepath.Join(filepath.Dir(dir), "away-1844")
	var once sync.Once

	report, err := f.repo.Verify(context.Background(), f.snapshot.ID, backupengine.VerifyRequest{Level: model.LevelContentFull, Pace: func(context.Context, int) error {
		once.Do(func() {
			if err := os.Rename(dir, away); err != nil {
				t.Error(err)
			}
		})
		return nil
	}})
	if renameErr := os.Rename(away, dir); renameErr != nil {
		t.Fatal(renameErr)
	}

	if !errors.Is(err, backupengine.ErrReadStopped) {
		t.Errorf("Verify: %v with %d findings, want ErrReadStopped for a repository that stopped answering", err, len(report.Errors))
	}
	again, err := f.repo.Verify(context.Background(), f.snapshot.ID, backupengine.VerifyRequest{Level: model.LevelContentFull})
	if err != nil || len(again.Errors) != 0 {
		t.Errorf("after the repository came back: %v with findings %v, want a clean read", err, again.Errors)
	}
}

func TestAFullVerificationOfAReachableRepositoryMissingAPackIsDamage_1844(t *testing.T) {
	f := newVerifyFixture(t)
	damaged := f.reopenDamaged(t, func(dir string) { removeLargestBlob(t, dir) })

	report, err := damaged.Verify(context.Background(), f.snapshot.ID, backupengine.VerifyRequest{Level: model.LevelContentFull})

	if err == nil || errors.Is(err, backupengine.ErrReadStopped) {
		t.Fatalf("Verify: %v, want damage and not a stopped read: the repository answers and the pack is not there", err)
	}
	if len(report.Errors) == 0 {
		t.Errorf("no findings for a missing pack in a reachable repository")
	}
}
