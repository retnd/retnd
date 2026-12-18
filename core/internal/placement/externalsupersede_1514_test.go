package placement_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/internal/keycustody"
	"github.com/retnd/retnd/core/internal/placement"
)

func plantSuperseded1514(t *testing.T, f *fixture, oldID string) {
	t.Helper()
	_, recipient, err := keycustody.AgeFormat{}.Generate()
	if err != nil {
		t.Fatal(err)
	}
	next := keycustody.KeyRecord{ID: "xfeedfacefeedface", Provider: keycustody.ProviderExternal, Recipient: recipient, Created: testNow2, Status: keycustody.StatusActive, SuiteID: keycustody.AgeFormatID}
	if err := keycustody.NewJournalRegistry(f.journal).AddKey(f.ctx, next, oldID); err != nil {
		t.Fatalf("planting %s as superseded: %v", oldID, err)
	}
}

func TestNothingNewIsWrittenUnderASupersededExternalKey_1514(t *testing.T) {
	f, keys, ref, _ := newExternalFixture(t)
	rec, err := keys.RegisterExternal(f.ctx, ref, testNow2)
	if err != nil {
		t.Fatal(err)
	}
	plantSuperseded1514(t, f, rec.ID)

	f.runCycle()
	f.guard.fail()
	mv := f.onlyMove()
	if placement.Phase(mv.Phase) == placement.Done {
		t.Fatalf("a copy was written under external key %s after it was superseded", rec.ID)
	}
	if n := f.medium.uploadCount(); n != 0 {
		t.Fatalf("%d upload(s) under a superseded external key", n)
	}
	if entries, _ := os.ReadDir(filepath.Join(f.localDir, placement.StagingDirName)); len(entries) != 0 {
		t.Fatalf("staging holds %d entries after the refusal", len(entries))
	}
	if !strings.Contains(mv.Error, rec.ID) || !strings.Contains(mv.Error, "superseded") {
		t.Fatalf("the refusal %q does not name the key and its status", mv.Error)
	}
	if !strings.Contains(mv.Error, placement.ErrKeyUnresolvable.Error()) {
		t.Fatalf("the refusal %q is not the key-unresolvable class", mv.Error)
	}
	if !f.localExists() {
		t.Fatal("the local source is gone")
	}
}

func TestRetiringAnActiveExternalKeyNamesSupersede_1514(t *testing.T) {
	f, keys, ref, _ := newExternalFixture(t)
	rec, err := keys.RegisterExternal(f.ctx, ref, testNow2)
	if err != nil {
		t.Fatal(err)
	}
	err = placement.RetireKey(f.ctx, f.journal, nil, rec.ID, testNow2)
	if !errors.Is(err, placement.ErrKeyStillActive) {
		t.Fatalf("retiring an active external key = %v, want ErrKeyStillActive", err)
	}
	if !strings.Contains(err.Error(), "retnd encryption key supersede "+rec.ID) {
		t.Fatalf("the refusal %q does not name the verb that helps: supersede", err)
	}
	if strings.Contains(err.Error(), "rotate to a new key") {
		t.Fatalf("the refusal %q tells an external key's operator to rotate, which cannot help", err)
	}
}

func TestRetiringASupersededExternalKeyIsRefusedNamingTheCopiesThenSucceeds_1514(t *testing.T) {
	t.Run("refused while an ACTIVE copy records it", func(t *testing.T) {
		f, keys, _, _ := newExternalFixture(t)
		if report := f.runCycle(); report.Completed != 1 {
			t.Fatalf("control: the first copy did not complete: %+v", report)
		}
		rec := externalRow(t, f, keys)
		plantSuperseded1514(t, f, rec.ID)
		err := placement.RetireKey(f.ctx, f.journal, nil, rec.ID, testNow2)
		var inUse *placement.KeyInUseError
		if !errors.As(err, &inUse) || len(inUse.Copies) != 1 || inUse.Copies[0].Artifact != f.artifact {
			t.Fatalf("retire = %v, want a refusal naming the copy of %s", err, f.artifact)
		}
	})
	t.Run("retired once no copy records it", func(t *testing.T) {
		f, keys, ref, _ := newExternalFixture(t)
		rec, err := keys.RegisterExternal(f.ctx, ref, testNow2)
		if err != nil {
			t.Fatal(err)
		}
		plantSuperseded1514(t, f, rec.ID)
		if err := placement.RetireKey(f.ctx, f.journal, nil, rec.ID, testNow2); err != nil {
			t.Fatalf("retiring a superseded external key no copy records = %v", err)
		}
		k, err := f.journal.EncryptionKey(f.ctx, rec.ID)
		if err != nil || k.Status != "retired" {
			t.Fatalf("key %s = %+v (err %v), want retired", rec.ID, k, err)
		}
	})
}
