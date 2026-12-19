package service

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/internal/obs"
	"github.com/retnd/retnd/core/internal/state"
)

func TestARunCutShortByThePerRunBoundSaysHowManyCopiesItLeftForTheNextRun_1517(t *testing.T) {
	f, _, _, oldKey := fromLocalFixture(t)
	one := 1
	f.b.state.Load().inner.Config.MaxMovesPerCycle = &one
	ctx := context.Background()
	started, err := f.b.StartReencrypt(ctx, apicontract.StartReencryptRequest{KeyID: oldKey, DestinationMedium: "other", FromLocal: true})
	if err != nil {
		t.Fatalf("StartReencrypt: %v", err)
	}
	idle(t, f)
	rec, err := f.b.AssuranceOperation(ctx, started.OperationID)
	if err != nil {
		t.Fatalf("AssuranceOperation: %v", err)
	}
	if rec.State != AssuranceOpDidNotComplete {
		t.Fatalf("state %q, want did_not_complete", rec.State)
	}
	ends := linesOf1517(rec, obs.EventReencryptEnd)
	if len(ends) != 1 || fieldValue(ends[0].Fields, "selected") != "2" || fieldValue(ends[0].Fields, "planned") != "1" || fieldValue(ends[0].Fields, "left") != "1" {
		t.Fatalf("end lines %+v, want one with selected=2 planned=1 left=1", ends)
	}
	if !strings.Contains(rec.Reason, "1 left for the next run") || !strings.Contains(rec.Reason, "at most 1") {
		t.Errorf("reason %q, want it to say one copy was left for the next run and that a run moves at most 1", rec.Reason)
	}
}

func alreadyEncryptedFixture(t *testing.T) (*recoveryFixture, apicontract.StartEncryptExistingRequest) {
	t.Helper()
	f, a := retroFixture(t, "a.dump")
	ctx := context.Background()
	keys, err := f.b.ListEncryptionKeys(ctx)
	if err != nil || len(keys.Keys) == 0 {
		t.Fatalf("keys: %+v err=%v", keys, err)
	}
	if err := f.b.journal.RecordPlacementEncryption(ctx, a, "warm", state.PlacementEncryption{
		FormatID: "age/v1", FormatVersion: 1, KeyID: keys.Keys[0].ID,
		StoredHash: strings.Repeat("e", 64), StoredHashAlg: "sha256", StoredSize: int64(len(f.data)) + 200,
	}); err != nil {
		t.Fatalf("seeding the encrypted copy: %v", err)
	}
	return f, retroReq(a)
}

func TestAnEncryptExistingRunThatRefusesItsCopyLeavesItsReportOnTheOperation_1517(t *testing.T) {
	f, req := alreadyEncryptedFixture(t)
	ctx := context.Background()
	started, err := f.b.StartEncryptExisting(ctx, req)
	if err != nil {
		t.Fatalf("StartEncryptExisting: %v", err)
	}
	idle(t, f)
	rec, err := f.b.AssuranceOperation(ctx, started.OperationID)
	if err != nil {
		t.Fatalf("the run answered 202 and left nothing to read back: %v", err)
	}
	if rec.Kind != opKindEncryptExisting || rec.State != AssuranceOpDidNotComplete || rec.BackupSetID != req.BackupSetID {
		t.Fatalf("record kind=%q state=%q set=%q, want an encrypt_existing of %s that did not complete", rec.Kind, rec.State, rec.BackupSetID, req.BackupSetID)
	}
	if !strings.Contains(rec.Reason, "0 of 1") || !strings.Contains(rec.Reason, "1 refused") {
		t.Errorf("reason %q, want it to say none of the one copy was encrypted and one was refused", rec.Reason)
	}
	refused := linesOf1517(rec, obs.EventEncryptExistingRefused)
	if len(refused) != 1 || fieldValue(refused[0].Fields, "artifact") != req.ArtifactID || fieldValue(refused[0].Fields, "refusal") != "already_encrypted" {
		t.Fatalf("refusal lines %+v, want one naming %s as already_encrypted", refused, req.ArtifactID)
	}
	if len(linesOf1517(rec, obs.EventEncryptExistingStart)) != 1 || len(linesOf1517(rec, obs.EventEncryptExistingEnd)) != 1 {
		t.Errorf("lines %+v, want one start and one end under %s", rec.Events, started.OperationID)
	}
}

func TestEncryptExistingLinesAddUpToTheRecord_1517(t *testing.T) {
	at := time.Date(2026, 12, 19, 1, 0, 0, 0, time.UTC)
	set := []LiveActivityField{{Key: "op_id", Value: "op"}, {Key: "backup_set", Value: "alpha/nightly"}}
	start := LiveActivityEvent{Sequence: 1, At: at, Event: obs.EventEncryptExistingStart, Action: obs.ActionEncryptExisting, Fields: set}
	end := LiveActivityEvent{Sequence: 2, At: at.Add(time.Minute), Event: obs.EventEncryptExistingEnd, Action: obs.ActionEncryptExisting, Result: string(obs.ResultSuccess), Fields: set}
	rec := summariseAssuranceOperation("op", []LiveActivityEvent{start, end}, false)
	if rec.Kind != opKindEncryptExisting || rec.State != AssuranceOpPassed || rec.BackupSetID != "alpha/nightly" || !rec.EndedAt.Equal(at.Add(time.Minute)) {
		t.Fatalf("record %+v, want an encrypt_existing of alpha/nightly that passed at its end line", rec)
	}
	if rec := summariseAssuranceOperation("op", []LiveActivityEvent{start}, true); rec.Kind != opKindEncryptExisting || rec.State != AssuranceOpRunning {
		t.Fatalf("record %+v, want an encrypt_existing still running", rec)
	}
}

func TestEveryKindTheCancelRouteAnswersIsOneTheContractDeclares_1517(t *testing.T) {
	raw, err := os.ReadFile("../../api/v1/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Components struct {
			Schemas map[string]struct {
				Properties map[string]struct {
					Enum []string `json:"enum"`
				} `json:"properties"`
			} `json:"schemas"`
		} `json:"components"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	declared := map[string]bool{}
	for _, k := range doc.Components.Schemas["AssuranceOperationCancelled"].Properties["kind"].Enum {
		declared[k] = true
	}
	f := newRecoveryFixture(t, fixtureOpts{})
	for _, kind := range []string{opKindScrub, opKindRecoveryTest, opKindReencrypt, opKindEncryptExisting} {
		id := "op-" + kind
		f.b.ops.mu.Lock()
		f.b.ops.add(&assuranceOp{id: id, kind: kind, cancel: func(error) {}})
		f.b.ops.mu.Unlock()
		got, err := f.b.CancelAssuranceOperation(context.Background(), id)
		if err != nil {
			t.Fatalf("cancel %s: %v", kind, err)
		}
		if !declared[got.Kind] {
			t.Errorf("cancelling a %s answers kind %q, which AssuranceOperationCancelled does not declare (%v)", kind, got.Kind, doc.Components.Schemas["AssuranceOperationCancelled"].Properties["kind"].Enum)
		}
		f.b.ops.finish(id)
	}
}
