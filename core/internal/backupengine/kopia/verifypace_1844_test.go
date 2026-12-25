package kopia_test

import (
	"context"
	"errors"
	"sync/atomic"
	"testing"

	"github.com/retnd/retnd/core/internal/backupengine"
	"github.com/retnd/retnd/core/internal/model"
)

func TestAFullVerificationPacesEveryByteItReads_1844(t *testing.T) {
	t.Parallel()

	f := newVerifyFixture(t)
	var paced atomic.Int64

	report, err := f.repo.Verify(context.Background(), f.snapshot.ID, backupengine.VerifyRequest{
		Level: model.LevelContentFull,
		Pace: func(_ context.Context, n int) error {
			paced.Add(int64(n))
			return nil
		},
	})
	if err != nil {
		t.Fatalf("Verify: %v (%v)", err, report.Errors)
	}

	if report.BytesVerified != f.bytes {
		t.Fatalf("the verification read %d bytes of a %d byte tree", report.BytesVerified, f.bytes)
	}
	if paced.Load() != report.BytesVerified {
		t.Errorf("the pacer was told about %d bytes, want exactly the %d the verification read", paced.Load(), report.BytesVerified)
	}
}

func TestAStructuralVerificationReadsNothingSoItPacesNothing_1844(t *testing.T) {
	t.Parallel()

	f := newVerifyFixture(t)
	var calls atomic.Int64

	if _, err := f.repo.Verify(context.Background(), f.snapshot.ID, backupengine.VerifyRequest{
		Level: model.LevelStructural,
		Pace: func(context.Context, int) error {
			calls.Add(1)
			return nil
		},
	}); err != nil {
		t.Fatalf("Verify: %v", err)
	}
	if calls.Load() != 0 {
		t.Errorf("the pacer was called %d times by a verification that reads no content", calls.Load())
	}
}

func TestAPacerThatStopsTheReadIsNotReportedAsDamage_1844(t *testing.T) {
	t.Parallel()

	f := newVerifyFixture(t)
	stop := errors.New("the read limit would keep this read past its deadline")

	report, err := f.repo.Verify(context.Background(), f.snapshot.ID, backupengine.VerifyRequest{
		Level: model.LevelContentFull,
		Pace:  func(context.Context, int) error { return stop },
	})
	if !errors.Is(err, backupengine.ErrReadStopped) || !errors.Is(err, stop) {
		t.Fatalf("Verify: %v, want an error that is ErrReadStopped and carries the pacer's own", err)
	}
	if len(report.Errors) != 0 {
		t.Errorf("a read the pacer stopped reported findings %v, which a caller would read as damage", report.Errors)
	}
}
