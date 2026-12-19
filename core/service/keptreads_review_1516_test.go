package service

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/keycustody"
)

func TestAnAlertPassAfterARestartResolvesAKeptReferenceWhoseKeyIsRetired_1516(t *testing.T) {
	ctx := context.Background()
	f, k1, refA, refB := externalWorld1514(t)
	pointAt1514(t, f, refB, true)
	if _, err := f.b.keys.RegisterExternal(ctx, refB, time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.b.SupersedeEncryptionKey(ctx, k1); err != nil {
		t.Fatal(err)
	}
	if _, err := f.b.RetireEncryptionKey(ctx, k1); err != nil {
		t.Fatal(err)
	}
	restartCustody1513(f)
	if _, err := f.b.keys.ExternalKeysAtRisk(ctx); err != nil {
		t.Fatal(err)
	}
	view, err := f.b.EncryptionPolicy(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(view.PreviousExternalKeys) != 1 || view.PreviousExternalKeys[0].Source != refA.String() {
		t.Fatalf("kept list = %+v, want only %s", view.PreviousExternalKeys, refA)
	}
	if view.PreviousExternalKeys[0].LastKeyID != k1 {
		t.Fatalf("after a restart and an alert pass the kept reference reads last_key_id %q, want %s, so the card keeps Forget off for good once its key is retired", view.PreviousExternalKeys[0].LastKeyID, k1)
	}
}

func TestAKeptReferenceThatNowYieldsAnotherKeyReadsThatKeyAfterAnAlertPass_1516(t *testing.T) {
	ctx := context.Background()
	f, k1, refA, refB := externalWorld1514(t)
	if got := pointAt1514(t, f, refB, true); len(got.PreviousExternalKeys) != 1 || got.PreviousExternalKeys[0].LastKeyID != k1 {
		t.Fatalf("control: kept list = %+v, want %s last yielding %s", got.PreviousExternalKeys, refA, k1)
	}
	material, _, err := keycustody.AgeFormat{}.Generate()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(refA.File, append(material, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := f.b.keys.ExternalKeysAtRisk(ctx); err != nil {
		t.Fatal(err)
	}
	view, err := f.b.EncryptionPolicy(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(view.PreviousExternalKeys) != 1 {
		t.Fatalf("kept list = %+v, want one", view.PreviousExternalKeys)
	}
	if got := view.PreviousExternalKeys[0].LastKeyID; got == k1 || got == "" {
		t.Fatalf("the alert pass opened %s and saw it yield another key, but the kept reference still reads last_key_id %q", refA, got)
	}
}
