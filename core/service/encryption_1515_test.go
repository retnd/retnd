package service

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/internal/state"
)

func recordCopiesUnder(t *testing.T, f *recoveryFixture, key, prefix string, n int) {
	t.Helper()
	for i := 0; i < n; i++ {
		a := seedComplete(t, f, fmt.Sprintf("%s-%d.dump", prefix, i), "warm")
		if err := f.b.journal.RecordPlacementEncryption(context.Background(), a, "warm", state.PlacementEncryption{
			FormatID: fixtureSuite, FormatVersion: 1, KeyID: key,
			StoredHash: strings.Repeat("e", 64), StoredHashAlg: "sha256", StoredSize: int64(len(f.data)) + 200,
		}); err != nil {
			t.Fatalf("seeding a copy under %s: %v", key, err)
		}
	}
}

func TestTheRetireRefusalCarriesTheDryRunThroughTheService_1515(t *testing.T) {
	f, _, _, oldKey, _ := reencryptFixture(t)
	_, err := f.b.RetireEncryptionKey(context.Background(), oldKey)
	if !errors.Is(err, ErrEncryptionKeyInUse) {
		t.Fatalf("err = %v, want ErrEncryptionKeyInUse", err)
	}
	want := "retnd encryption reencrypt --key " + oldKey + " --dry-run"
	if !strings.Contains(err.Error(), want) {
		t.Errorf("the refusal the routes both return never names %q:\n%s", want, err)
	}
}

func TestTheKeyListCountsCopiesPerKeyNotPerSuite_1515(t *testing.T) {
	f := newRecoveryFixture(t, fixtureOpts{})
	fileBacked(t, f)
	ctx := context.Background()

	first, err := f.b.CreateEncryptionKey(ctx, fixtureSuite)
	if err != nil {
		t.Fatal(err)
	}
	recordCopiesUnder(t, f, first.ID, "first", 4)
	second, err := f.b.RotateEncryptionKey(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	recordCopiesUnder(t, f, second.ID, "second", 7)
	third, err := f.b.RotateEncryptionKey(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	recordCopiesUnder(t, f, third.ID, "third", 5)

	list, err := f.b.ListEncryptionKeys(ctx)
	if err != nil {
		t.Fatal(err)
	}
	type row struct {
		status string
		copies int
	}
	got := map[string]row{}
	for _, k := range list.Keys {
		if k.Suite != fixtureSuite {
			t.Fatalf("key %s is under suite %s, the fixture wants one suite for all three", k.ID, k.Suite)
		}
		got[k.ID] = row{k.Status, k.CopiesRecording}
	}
	want := map[string]row{first.ID: {"superseded", 4}, second.ID: {"superseded", 7}, third.ID: {"active", 5}}
	if len(got) != len(want) {
		t.Fatalf("the list holds %d keys, want 3: %+v", len(got), got)
	}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("key %s reads %+v, want %+v (a count by suite would read 16 for every key)", id, got[id], w)
		}
	}
}

func TestAKeyNoCopyRecordsCountsZeroNotAbsent_1515(t *testing.T) {
	f := newRecoveryFixture(t, fixtureOpts{})
	fileBacked(t, f)
	ctx := context.Background()
	key, err := f.b.CreateEncryptionKey(ctx, fixtureSuite)
	if err != nil {
		t.Fatal(err)
	}
	list, err := f.b.ListEncryptionKeys(ctx)
	if err != nil || len(list.Keys) != 1 || list.Keys[0].ID != key.ID || list.Keys[0].CopiesRecording != 0 {
		t.Fatalf("a key nothing records reads %+v (err=%v), want one key with a count of 0", list.Keys, err)
	}
}
