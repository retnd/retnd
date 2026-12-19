package service

import (
	"context"
	"runtime/debug"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/internal/app"
	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/copycrypt"
)

func TestAPatchNamingACommandUnderAPinnedSuiteRunsItOnce_1516(t *testing.T) {
	f := newRecoveryFixture(t, fixtureOpts{})
	fileBacked(t, f)
	cmd := newCommandKey1513(t, "ok", copycrypt.Default())
	got, err := f.b.PatchEncryptionPolicy(context.Background(), apicontract.EncryptionPolicyPatch{
		Mode:        config.RetainedCopyEncryptionRequired,
		KeyProvider: &apicontract.EncryptionKeyProvider{External: &apicontract.EncryptionKeyReference{Command: cmd.ref.Command}},
		Suite:       copycrypt.Default().ID(),
	})
	if err != nil {
		t.Fatalf("PatchEncryptionPolicy: %v", err)
	}
	if got.KeyProvider.LastKeyID == "" {
		t.Fatalf("the patch answers key_provider %+v, want the key the command yields", got.KeyProvider)
	}
	if got.RotationNeeded {
		t.Fatal("a command yielding a key of the pinned suite reads rotation_needed")
	}
	if runs := cmd.runs(t); runs != 1 {
		t.Fatalf("one policy patch ran the command it names %d times, want once per operation", runs)
	}
}

func TestAPanicInTheStartResolveLeavesTheEngineServing_1516(t *testing.T) {
	withStubbedRunCycle(t, func(*app.Service, context.Context) app.CycleReport { return app.CycleReport{} })
	f, _, _, _ := externalWorld1514(t)
	restartCustody1513(f)
	var panicked atomic.Bool
	f.b.keys.UseConfig(func() *config.Config {
		if strings.Contains(string(debug.Stack()), "resolveDeclared") && panicked.CompareAndSwap(false, true) {
			panic("custody could not read the configuration")
		}
		return f.b.state.Load().inner.Config
	})
	started := time.Now()
	if !runScheduleUntil(t, f.b, func() bool { return panicked.Load() && time.Since(started) > 300*time.Millisecond }) {
		t.Fatal("RunOnSchedule never reached the start resolve")
	}
	if !strings.Contains(f.log.String(), "resolve-declared-panic") {
		t.Fatalf("the recovered panic left no line in the log:\n%s", f.log.String())
	}
}
