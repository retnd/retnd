package app

import (
	"context"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/copycrypt"
	"github.com/retnd/retnd/core/internal/lifecycle"
	"github.com/retnd/retnd/core/internal/state"
)

func ledger1707(t *testing.T, f movedFixture) *state.Journal {
	t.Helper()
	j, ok := f.journal.(*state.Journal)
	if !ok {
		t.Fatalf("the fixture journal is %T, want *state.Journal", f.journal)
	}
	return j
}

func TestValidateAMediumObjectRetentionDeletedIsNotLost_1707(t *testing.T) {
	f := moveToMedium(t, newCommittedFixture(t), newValidateMedium(), config.StorageClassStandard, false)
	ctx := context.Background()
	if _, err := ledger1707(t, f).RecordRetentionIntent(ctx, f.artifact, validateMediumID, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}

	result, err := f.svc.ValidateArtifact(ctx, f.artifact, ValidateOptions{})
	if err != nil {
		t.Fatalf("ValidateArtifact: %v", err)
	}
	if !result.Passed || result.NewState == lifecycle.QuarantinedLost {
		t.Fatalf("result = %+v, want a pass: retention noted the delete of that object before it happened", result)
	}
	mustStayComplete(t, f)
}

func TestValidateAMediumObjectRetentionConfirmedGoneIsNotLost_1707(t *testing.T) {
	f := moveToMedium(t, newCommittedFixture(t), newValidateMedium(), config.StorageClassStandard, false)
	ctx := context.Background()
	id, err := ledger1707(t, f).RecordRetentionIntent(ctx, f.artifact, validateMediumID, time.Now().Add(-time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if err := ledger1707(t, f).ConfirmRetentionDeletion(ctx, id, time.Now().Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}

	result, err := f.svc.ValidateArtifact(ctx, f.artifact, ValidateOptions{})
	if err != nil {
		t.Fatalf("ValidateArtifact: %v", err)
	}
	if !result.Passed {
		t.Fatalf("result = %+v, want a pass", result)
	}
	mustStayComplete(t, f)
}

func TestValidateAMediumObjectThatVanishedWithNoRowStillReadsLost_1707(t *testing.T) {
	f := moveToMedium(t, newCommittedFixture(t), newValidateMedium(), config.StorageClassStandard, false)
	ctx := context.Background()

	result, err := f.svc.ValidateArtifact(ctx, f.artifact, ValidateOptions{})
	if err != nil {
		t.Fatalf("ValidateArtifact: %v", err)
	}
	if result.Passed || result.NewState != lifecycle.QuarantinedLost {
		t.Fatalf("result = %+v, want QUARANTINED_LOST: nothing explains the missing object", result)
	}
}

func TestValidateAWrongMediumObjectIsNotExplainedByARow_1707(t *testing.T) {
	f := newMovedFixture(t)
	ctx := context.Background()
	if _, err := ledger1707(t, f).RecordRetentionIntent(ctx, f.artifact, validateMediumID, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	f.store.put(f.key, "xxxxxxxxxxxxxxxxxxxx")

	result, err := f.svc.ValidateArtifact(ctx, f.artifact, ValidateOptions{Content: true})
	if err != nil {
		t.Fatalf("ValidateArtifact: %v", err)
	}
	if result.Passed || result.NewState != lifecycle.QuarantinedLost {
		t.Fatalf("result = %+v, want QUARANTINED_LOST: the object is there and wrong, a delete row does not excuse that", result)
	}
}

func TestValidateOneMediumCopyGoneWithARowAndOneWrongStillFails_1707(t *testing.T) {
	f := newMovedFixture(t)
	ctx := context.Background()
	if _, err := ledger1707(t, f).RecordRetentionIntent(ctx, f.artifact, validateMediumID, time.Now().Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	f.store.put(f.key, "short")

	result, err := f.svc.ValidateArtifact(ctx, f.artifact, ValidateOptions{})
	if err != nil {
		t.Fatalf("ValidateArtifact: %v", err)
	}
	if result.Passed {
		t.Fatalf("result = %+v, want a failure: the object is there at the wrong size", result)
	}
}

func encryptedMoved1707(t *testing.T, storedSize int, objectSize int) movedFixture {
	t.Helper()
	f := newMovedFixture(t)
	suite, ok := copycrypt.Lookup(copycrypt.AgeX25519ID)
	if !ok {
		t.Fatal("no age suite")
	}
	f.store.put(f.key, string(make([]byte, objectSize)))
	if err := ledger1707(t, f).RegisterEncryptionKey(context.Background(), state.EncryptionKey{ID: "k1", Provider: state.KeyProviderManaged, Recipient: "age1testrecipient", CreatedAt: time.Now().Add(-time.Hour)}); err != nil {
		t.Fatal(err)
	}
	err := ledger1707(t, f).RecordPlacementEncryption(context.Background(), f.artifact, validateMediumID, state.PlacementEncryption{
		FormatID: suite.ID(), FormatVersion: suite.Version(), KeyID: "k1",
		StoredHash: "ab", StoredHashAlg: "sha256", StoredSize: int64(storedSize),
	})
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestValidateAnEncryptedMediumCopyIsCheckedAgainstItsStoredSize_1707(t *testing.T) {
	f := encryptedMoved1707(t, 3282, 3282)
	result, err := f.svc.ValidateArtifact(context.Background(), f.artifact, ValidateOptions{})
	if err != nil {
		t.Fatalf("ValidateArtifact: %v", err)
	}
	if !result.Passed {
		t.Fatalf("result = %+v, want a pass: the object is the recorded ciphertext size, not the plaintext size", result)
	}
	mustStayComplete(t, f)
}

func TestValidateAnEncryptedMediumCopyOfTheWrongStoredSizeStillFails_1707(t *testing.T) {
	f := encryptedMoved1707(t, 3282, 3000)
	result, err := f.svc.ValidateArtifact(context.Background(), f.artifact, ValidateOptions{})
	if err != nil {
		t.Fatalf("ValidateArtifact: %v", err)
	}
	if result.Passed {
		t.Fatalf("result = %+v, want a failure: the stored size is wrong", result)
	}
}

func TestValidateContentOfAnEncryptedMediumCopyWithNoKeysIsNotAVerdict_1707(t *testing.T) {
	f := encryptedMoved1707(t, 3282, 3282)
	if _, err := f.svc.ValidateArtifact(context.Background(), f.artifact, ValidateOptions{Content: true}); err == nil {
		t.Fatal("want an error: nothing can open the copy, so nothing was checked and nothing may be called lost")
	}
	mustStayComplete(t, f)
}
