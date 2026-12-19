package service

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/app"
	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/copycrypt"
)

func commandWorld1516(t *testing.T, deployment, set commandKey1513) *recoveryFixture {
	t.Helper()
	f := newRecoveryFixture(t, fixtureOpts{pollEvery: time.Hour, cfg: func(cfg *config.Config) {
		cfg.RetainedCopyEncryption.KeyProvider = config.RetainedCopyKeyProvider{External: deployment.source()}
		cfg.Sources[0].BackupSets[0].RetainedCopyEncryption = config.RetainedCopyEncryption{
			Mode:        config.RetainedCopyEncryptionRequired,
			KeyProvider: config.RetainedCopyKeyProvider{External: set.source()},
		}
	}})
	fileBacked(t, f)
	return f
}

func TestAFailingCommandDeclaredTwiceRunsOnceAtStart_1516(t *testing.T) {
	withStubbedRunCycle(t, func(*app.Service, context.Context) app.CycleReport { return app.CycleReport{} })
	both := newCommandKey1513(t, "fail", copycrypt.Default())
	f := commandWorld1516(t, both, both)
	started := time.Now()
	runScheduleUntil(t, f.b, func() bool { return time.Since(started) > 1500*time.Millisecond })
	if got := both.runs(t); got != 1 {
		t.Fatalf("a failing command named by the deployment and by a set ran %d times at start, want once", got)
	}
}

func TestAHangingReferenceAtStartHoldsUpNeitherTheCycleNorShutdown_1516(t *testing.T) {
	var cycled atomic.Bool
	withStubbedRunCycle(t, func(*app.Service, context.Context) app.CycleReport {
		cycled.Store(true)
		return app.CycleReport{}
	})
	slow := newCommandKey1513(t, "sleep", copycrypt.Default())
	f := commandWorld1516(t, slow, newCommandKey1513(t, "ok", copycrypt.Default()))
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- f.b.RunOnSchedule(ctx) }()
	deadline := time.Now().Add(3 * time.Second)
	for !cycled.Load() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if !cycled.Load() {
		cancel()
		t.Fatal("the first scheduled cycle waited on a reference that hangs at start")
	}
	for slow.runs(t) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("RunOnSchedule returned %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("RunOnSchedule did not stop within 5s while a reference hung at start")
	}
}
