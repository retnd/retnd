package app

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/state"
)

func TestIssue1835_AFullReadByIntegrityReconcileCountsForTheScrubScheduleInTheSameCycle(t *testing.T) {
	bs := testBackupSet(t, t.TempDir())
	bs.AssuranceConfig = &config.AssuranceOverride{Priority: config.PriorityIntegrity}
	bs.Revalidation = scrubReval
	svc, counting := cycledService(t, []string{"a.dump"}, bs)
	path := filepath.Join(bs.LocalPath, "a.dump")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	svc.Now = fixedNow(epoch.Add(30 * 24 * time.Hour))
	counting.reset()

	svc.ReconcileAll(context.Background())
	if _, err := svc.Scrub(context.Background(), ScrubRequest{Trigger: state.ScrubBySchedule}); err != nil {
		t.Fatal(err)
	}

	if got := counting.read(path); got != info.Size() {
		t.Errorf("one cycle with its scrub read %d bytes of a %d byte copy, want it once", got, info.Size())
	}
}

func TestIssue1835_TheScrubReadsAnIntegrityCopyAgainOnceItsCadenceHasPassed(t *testing.T) {
	bs := testBackupSet(t, t.TempDir())
	bs.AssuranceConfig = &config.AssuranceOverride{Priority: config.PriorityIntegrity}
	bs.Revalidation = scrubReval
	svc, counting := cycledService(t, []string{"a.dump"}, bs)
	path := filepath.Join(bs.LocalPath, "a.dump")
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	svc.Now = fixedNow(epoch.Add(30 * 24 * time.Hour))
	svc.ReconcileAll(context.Background())
	counting.reset()

	svc.Now = fixedNow(epoch.Add(30*24*time.Hour + 3*scrubReval.Interval.Duration()))
	if _, err := svc.Scrub(context.Background(), ScrubRequest{Trigger: state.ScrubBySchedule}); err != nil {
		t.Fatal(err)
	}

	if got := counting.read(path); got != info.Size() {
		t.Errorf("the scrub read %d bytes of a copy last read three cadences ago, want its %d", got, info.Size())
	}
}
