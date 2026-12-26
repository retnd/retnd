package retention

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/lifecycle"
	"github.com/retnd/retnd/core/internal/model"
	"github.com/retnd/retnd/core/internal/state"
)

type fakeLedger1707 struct {
	t             *testing.T
	path          string
	events        []string
	intentErr     error
	confirmErr    error
	fileAtIntent  bool
	fileAtConfirm bool
}

func (l *fakeLedger1707) RecordRetentionIntent(_ context.Context, _ model.ArtifactID, medium string, _ time.Time) (int64, error) {
	if l.intentErr != nil {
		return 0, l.intentErr
	}
	_, err := os.Stat(l.path)
	l.fileAtIntent = err == nil
	l.events = append(l.events, "intent "+medium)
	return 7, nil
}

func (l *fakeLedger1707) ConfirmRetentionDeletion(_ context.Context, id int64, _ time.Time) error {
	_, err := os.Stat(l.path)
	l.fileAtConfirm = err == nil
	l.events = append(l.events, "confirm")
	return l.confirmErr
}

func (l *fakeLedger1707) WithdrawRetentionIntent(context.Context, int64) error {
	l.events = append(l.events, "withdraw")
	return nil
}

func ledgerCase1707(t *testing.T) (string, []state.Record, *fakeLedger1707, func(DeletionLedger) ([]PruneVerdict, error)) {
	t.Helper()
	root := t.TempDir()
	set := gfsMustSet(t, "ledger-1707", "set")
	artifact := gfsMustArtifact(t, set, "old.zst")
	path := filepath.Join(root, "old.zst")
	pruneWriteFile(t, path, "an unprotected restore point")
	rec := pruneRecord(artifact, lifecycle.Complete, pruneNow.Add(-365*24*time.Hour), path)
	rec.Placements = []state.Placement{{Medium: state.MediumLocal, Location: path, Status: state.PlacementActive}}
	records := []state.Record{rec}
	ledger := &fakeLedger1707{t: t, path: path}
	apply := func(l DeletionLedger) ([]PruneVerdict, error) {
		return PruneApplyRecorded(context.Background(), pruneNow, pruneTodayOnlyChain(), pruneBackupSet(set, root), records, AllLocal, nil, nil, l)
	}
	return path, records, ledger, apply
}

func TestTheDeleteIsNotedBeforeTheFileGoesAndConfirmedAfter_1707(t *testing.T) {
	path, _, ledger, apply := ledgerCase1707(t)
	verdicts, err := apply(ledger)
	if err != nil {
		t.Fatal(err)
	}
	if v := pruneFindVerdict(t, verdicts, "old.zst"); v.Action != PruneDelete {
		t.Fatalf("Action = %s (%s)", v.Action, v.Reason)
	}
	pruneMustNotExist(t, path)
	if len(ledger.events) != 2 || ledger.events[0] != "intent local" || ledger.events[1] != "confirm" {
		t.Fatalf("events = %v, want an intent then a confirm", ledger.events)
	}
	if !ledger.fileAtIntent {
		t.Error("the intent was written after the file was already gone")
	}
	if ledger.fileAtConfirm {
		t.Error("the confirm was written while the file was still there")
	}
}

func TestADeleteTheJournalCannotNoteRemovesNothing_1707(t *testing.T) {
	for name, cause := range map[string]error{
		"a plain failure": errors.New("database is locked"),
		"a full disk":     errors.New("database or disk is full"),
	} {
		t.Run(name, func(t *testing.T) {
			path, _, ledger, apply := ledgerCase1707(t)
			ledger.intentErr = cause
			verdicts, err := apply(ledger)
			if err != nil {
				t.Fatal(err)
			}
			v := pruneFindVerdict(t, verdicts, "old.zst")
			if v.Action != PruneRefuse {
				t.Fatalf("Action = %s, want REFUSE", v.Action)
			}
			pruneMustExist(t, path)
			if !strings.Contains(v.Reason, "journal could not be written") || !strings.Contains(v.Reason, "nothing was removed") {
				t.Errorf("Reason = %q", v.Reason)
			}
			if name == "a full disk" && !strings.Contains(v.Reason, "is full") {
				t.Errorf("Reason = %q does not say the disk is full", v.Reason)
			}
		})
	}
}

func TestAFailedRemoveWithdrawsTheIntent_1707(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root removes files from a read-only directory")
	}
	path, _, ledger, apply := ledgerCase1707(t)
	dir := filepath.Dir(path)
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	verdicts, err := apply(ledger)
	if err != nil {
		t.Fatal(err)
	}
	if v := pruneFindVerdict(t, verdicts, "old.zst"); v.Action != PruneRefuse {
		t.Fatalf("Action = %s, want REFUSE", v.Action)
	}
	if len(ledger.events) != 2 || ledger.events[1] != "withdraw" {
		t.Fatalf("events = %v, want an intent then a withdraw", ledger.events)
	}
}

func TestAFailedConfirmStillCountsTheDeleteAndLeavesTheIntentOpen_1707(t *testing.T) {
	path, _, ledger, apply := ledgerCase1707(t)
	ledger.confirmErr = errors.New("database is locked")
	verdicts, err := apply(ledger)
	if err != nil {
		t.Fatal(err)
	}
	if v := pruneFindVerdict(t, verdicts, "old.zst"); v.Action != PruneDelete {
		t.Fatalf("Action = %s, want DELETE: the file is gone", v.Action)
	}
	pruneMustNotExist(t, path)
	for _, e := range ledger.events {
		if e == "withdraw" {
			t.Fatal("a delete that happened had its intent withdrawn")
		}
	}
}

func TestNoLedgerMeansNoDelete_1707(t *testing.T) {
	path, _, _, apply := ledgerCase1707(t)
	if _, err := apply(nil); err == nil {
		t.Fatal("an apply with no ledger went ahead")
	}
	pruneMustExist(t, path)
}

func TestACopyTheJournalDoesNotKnowIsNotDeleted_1707(t *testing.T) {
	path, _, ledger, apply := ledgerCase1707(t)
	ledger.intentErr = state.ErrPlacementNotFound
	verdicts, err := apply(ledger)
	if err != nil {
		t.Fatal(err)
	}
	if v := pruneFindVerdict(t, verdicts, "old.zst"); v.Action != PruneRefuse {
		t.Fatalf("Action = %s, want REFUSE", v.Action)
	}
	pruneMustExist(t, path)
}
