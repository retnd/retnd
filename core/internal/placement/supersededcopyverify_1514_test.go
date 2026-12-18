package placement_test

import (
	"testing"

	"github.com/retnd/retnd/core/internal/keycustody"
	"github.com/retnd/retnd/core/internal/placement"
	"github.com/retnd/retnd/core/internal/secretref"
)

func TestACopyUnderASupersededExternalKeyDecryptVerifiesThroughAKeptReference_1514(t *testing.T) {
	f, keys, kept, _ := newExternalFixture(t)
	if report := f.runCycle(); report.Completed != 1 {
		t.Fatalf("setup: the copy under the old key was not written: %+v (move error %q)", report, f.onlyMove().Error)
	}
	enc, ok, err := f.journal.PlacementEncryption(f.ctx, f.artifact, testMedium)
	if err != nil || !ok {
		t.Fatalf("setup: PlacementEncryption = %+v, %v, %v", enc, ok, err)
	}
	p, _ := f.placement(testMedium)
	next, _ := externalKeyAt(t, "next.key")
	unrelated, _ := externalKeyAt(t, "unrelated.key")
	keys.UseExternalRefs(func() []secretref.Ref { return []secretref.Ref{next, unrelated, kept} })
	if _, changed, err := keys.SupersedeExternal(f.ctx, enc.KeyID, []keycustody.Writer{{Name: "the set's key provider", Ref: next}}); err != nil || !changed {
		t.Fatalf("superseding %s = changed %v, %v", enc.KeyID, changed, err)
	}
	medium, _, err := f.engine.Mediums.Resolve(testMedium)
	if err != nil {
		t.Fatal(err)
	}

	res, err := placement.VerifyCopy(f.ctx, f.engine.Store, keys, medium, p, &enc, placement.Content, testNow2)
	if err != nil || !res.Passed || res.Class != placement.Content {
		t.Fatalf("the copy under superseded key %s no longer decrypt-verifies through the kept reference: %+v, %v", enc.KeyID, res, err)
	}
}
