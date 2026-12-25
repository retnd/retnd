package reconcile

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/lifecycle"
)

func TestIssue1831_AnEarlierReadIsNotReusedForARestorePointReplacedAtTheSameSize(t *testing.T) {
	rig := newMetadataRig(t, lifecycle.Complete, "a.dump")
	ctx := context.Background()
	artifact := rig.order[0]
	path := rig.paths[artifact]
	rec, err := rig.journal.Get(ctx, artifact)
	if err != nil {
		t.Fatal(err)
	}
	reading, err := ReadBeforeDelete(ctx, rig.deps, rec)
	if err != nil {
		t.Fatal(err)
	}
	size := rig.fs.total()

	deps := rig.deps
	deps.Prior = &reading
	hold, quarantined, err := ConfirmBeforeDelete(ctx, deps, testSource, rec)
	if err != nil || hold != "" || quarantined {
		t.Fatalf("an unchanged file: hold=%q quarantined=%v err=%v", hold, quarantined, err)
	}
	if got := rig.fs.total(); got != size {
		t.Errorf("an unchanged file was read again: %d bytes after the first read of %d", got, size)
	}

	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	body[0] ^= 0xff
	if err := os.WriteFile(path, body, 0o600); err != nil {
		t.Fatal(err)
	}
	earlier := time.Now().Add(-96 * time.Hour)
	if err := os.Chtimes(path, earlier, earlier); err != nil {
		t.Fatal(err)
	}
	hold, quarantined, err = ConfirmBeforeDelete(ctx, deps, testSource, rec)
	if err != nil {
		t.Fatal(err)
	}
	if !quarantined {
		t.Errorf("a file replaced at the same size was passed on the strength of the earlier read: hold=%q", hold)
	}
	if got := rig.fs.total(); got <= size {
		t.Errorf("the replaced file was not read again")
	}
}
