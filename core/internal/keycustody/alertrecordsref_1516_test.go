package keycustody_test

import (
	"context"
	"testing"

	"github.com/retnd/retnd/core/internal/secretref"
)

func TestTheAlertPassRecordsTheKeyAKeptReferenceYields_1516(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	refOld, _ := externalKeyFile(t)
	refNew, _ := externalKeyFile(t)
	before := openStore(t, root)
	before.UseExternalRefs(func() []secretref.Ref { return []secretref.Ref{refOld} })
	old, err := before.RegisterExternal(ctx, refOld, fixedNow)
	if err != nil {
		t.Fatal(err)
	}

	after := openStore(t, root)
	after.UseExternalRefs(func() []secretref.Ref { return []secretref.Ref{refNew, refOld} })
	if id, ok := after.LastExternalKeyID(refOld); ok {
		t.Fatalf("control: a store opened after a restart already knows %s yields %s", refOld, id)
	}
	if got, err := after.UnreadableExternalKeys(ctx); err != nil || len(got) != 0 {
		t.Fatalf("the alert pass = %v, %v, want nothing unreadable", got, err)
	}
	if id, ok := after.LastExternalKeyID(refOld); !ok || id != old.ID {
		t.Fatalf("after the alert pass the kept reference last yielded %q (%v), want %s", id, ok, old.ID)
	}
}
