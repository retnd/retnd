package service

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/obs"
)

const copiesLockSuffix = ".copies-lock"

var ErrCopiesLockBusy = errors.New("service: another process holds this deployment's copies lock")

func HoldCopyWriting(configPath string) (func(), error) {
	cfg, err := config.Load(config.ResolvePath(configPath))
	if err != nil || cfg.State.Database == "" {
		return func() {}, nil
	}
	lock, err := acquireCopiesLock(cfg.State.Database+copiesLockSuffix, false)
	if err != nil {
		if errors.Is(err, ErrCopiesLockBusy) {
			return func() {}, fmt.Errorf("%w: another process is changing which key references this deployment keeps, and a copy written meanwhile could land under a key nobody references; run this command again in a moment", ErrOperationAlreadyRunning)
		}
		msg := fmt.Sprintf("could not take the copies lock (%v); this run goes ahead without it, so a forget or reset in another process cannot tell it is writing copies", err)
		fmt.Fprintf(os.Stderr, "retnd: %s\n", msg)
		obs.New(os.Stderr, obs.LevelFromEnv()).Event(context.Background(), obs.LevelWarn, "copies_lock_unavailable", msg)
		return func() {}, nil
	}
	return lock.release, nil
}

func (b *BackupService) holdCopyingStill() (func(), error) {
	st := b.state.Load()
	if st == nil || st.inner == nil || st.inner.Config == nil || st.inner.Config.State.Database == "" {
		return func() {}, nil
	}
	lock, err := acquireCopiesLock(st.inner.Config.State.Database+copiesLockSuffix, true)
	if err != nil {
		if errors.Is(err, ErrCopiesLockBusy) {
			return func() {}, fmt.Errorf("%w: another process is writing copies for this deployment, and a copy it is writing cannot be counted yet; try again when it ends", ErrOperationAlreadyRunning)
		}
		return func() {}, fmt.Errorf("%w: the copies lock could not be taken (%v), so nothing was changed; if the file belongs to another user, change its owner to the user that runs retnd, or remove it while nothing is writing copies, then try again", ErrOperationAlreadyRunning, err)
	}
	return lock.release, nil
}
