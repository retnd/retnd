package app

import (
	"context"
	"testing"

	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/localread"
	"github.com/retnd/retnd/core/internal/model"
)

func reconcileErrors1831(reports []ReconcileSetReport) int {
	n := 0
	for _, r := range reports {
		n += len(r.Report.Errors)
	}
	return n
}

func TestReconcile_ADiskThatCannotBeReadIsNotALostCopy_1831(t *testing.T) {
	bs := testBackupSet(t, t.TempDir())
	bs.AssuranceConfig = &config.AssuranceOverride{Priority: config.PriorityIntegrity}
	svc, _ := cycledService(t, []string{"a.dump"}, bs)
	id, err := model.NewArtifactID(bs.ID, "a.dump")
	if err != nil {
		t.Fatal(err)
	}
	good := svc.Reads
	svc.Reads = localread.New(localread.Options{FS: &unreadableFS{pathCountingFS: pathCountingFS{bytes: map[string]int64{}}, unreadable: "a.dump"}})
	for pass := 0; pass < 3; pass++ {
		report := svc.ReconcileAll(context.Background())
		rec, _ := svc.Journal.Get(context.Background(), id)
		if rec.State != "COMPLETE" {
			t.Fatalf("pass %d: one input/output error took a good copy to %s", pass, rec.State)
		}
		if reconcileErrors1831(report) == 0 {
			t.Errorf("pass %d: nothing told anybody the copy could not be read", pass)
		}
	}
	svc.Reads = good
	report := svc.ReconcileAll(context.Background())
	rec, _ := svc.Journal.Get(context.Background(), id)
	if rec.State != "COMPLETE" || reconcileErrors1831(report) != 0 {
		t.Errorf("after the disk reads again: state %s, %d errors", rec.State, reconcileErrors1831(report))
	}
}
