package service

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/internal/app"
	"github.com/retnd/retnd/core/internal/copycrypt"
	"github.com/retnd/retnd/core/internal/secretref"
)

func lastKeyOf1516(t *testing.T, p apicontract.EncryptionKeyProviderState) string {
	t.Helper()
	raw, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	id, _ := m["last_key_id"].(string)
	return id
}

func yieldedKey1516(t *testing.T, f *recoveryFixture, ref secretref.Ref) string {
	t.Helper()
	ctx := context.Background()
	s, err := NewKeyCustody(func() string { return f.b.configPath }, f.b.journal).Store(ctx)
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.ExternalKeyID(ctx, ref)
	if err != nil {
		t.Fatalf("resolving %s: %v", ref, err)
	}
	return id
}

func TestTheDeploymentProviderNamesTheKeyItsReferenceYields_1516(t *testing.T) {
	ctx := context.Background()
	f, k1, _, refB := externalWorld1514(t)
	before, err := f.b.EncryptionPolicy(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got := lastKeyOf1516(t, before.KeyProvider); got != k1 {
		t.Fatalf("key_provider.last_key_id = %q after the reference was resolved, want %s", got, k1)
	}
	answer := pointAt1514(t, f, refB, false)
	view, err := f.b.EncryptionPolicy(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := yieldedKey1516(t, f, refB)
	if want == k1 {
		t.Fatal("fixture: the new reference yields the old key")
	}
	if got := lastKeyOf1516(t, answer.KeyProvider); got != want {
		t.Fatalf("the patch to %s answers key_provider.last_key_id %q, want %s, so the card names the old key as the one in force", refB, got, want)
	}
	if got := lastKeyOf1516(t, view.KeyProvider); got != want {
		t.Fatalf("GET /encryption/policy after the patch reads key_provider.last_key_id %q, want %s", got, want)
	}
	if len(view.Sets) != 1 || lastKeyOf1516(t, view.Sets[0].EffectiveKeyProvider) != want {
		t.Fatalf("an inheriting set's effective_key_provider = %+v, want last_key_id %s", view.Sets, want)
	}
}

func TestASetsOwnReferenceNamesTheKeyItYields_1516(t *testing.T) {
	ctx := context.Background()
	f, k1, _, _ := externalWorld1514(t)
	refS, _ := externalRefFile(t)
	answer, err := f.b.SetBackupSetEncryption(ctx, "production/postgres", apicontractOverride1516(refS, false))
	if err != nil {
		t.Fatalf("giving the set its own reference: %v", err)
	}
	view, err := f.b.EncryptionPolicy(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := yieldedKey1516(t, f, refS)
	if got := lastKeyOf1516(t, answer.KeyProvider); got != want {
		t.Fatalf("the set PUT answers key_provider.last_key_id %q, want %s", got, want)
	}
	if got := lastKeyOf1516(t, answer.EffectiveKeyProvider); got != want {
		t.Fatalf("the set PUT answers effective_key_provider.last_key_id %q, want %s", got, want)
	}
	if len(view.Sets) != 1 || lastKeyOf1516(t, view.Sets[0].KeyProvider) != want || lastKeyOf1516(t, view.Sets[0].EffectiveKeyProvider) != want {
		t.Fatalf("GET /encryption/policy sets = %+v, want the set's own key %s", view.Sets, want)
	}
	if got := lastKeyOf1516(t, view.KeyProvider); got != k1 {
		t.Fatalf("the deployment's key_provider.last_key_id = %q after a set named its own reference, want %s", got, k1)
	}
}

func TestTheServingEngineResolvesTheDeclaredReferencesOnceAtStart_1516(t *testing.T) {
	withStubbedRunCycle(t, func(*app.Service, context.Context) app.CycleReport { return app.CycleReport{} })
	ctx := context.Background()
	f, k1, _, refB := externalWorld1514(t)
	pointAt1514(t, f, refB, true)
	restartCustody1513(f)
	view, err := f.b.EncryptionPolicy(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(view.PreviousExternalKeys) != 1 || view.PreviousExternalKeys[0].LastKeyID != "" {
		t.Fatalf("control: after a restart the kept list = %+v, want one reference not resolved yet", view.PreviousExternalKeys)
	}
	want := yieldedKey1516(t, f, refB)
	resolved := runScheduleUntil(t, f.b, func() bool {
		v, err := f.b.EncryptionPolicy(ctx)
		return err == nil && len(v.PreviousExternalKeys) == 1 && v.PreviousExternalKeys[0].LastKeyID == k1 && lastKeyOf1516(t, v.KeyProvider) == want
	})
	if !resolved {
		v, _ := f.b.EncryptionPolicy(ctx)
		t.Fatalf("RunOnSchedule ran for 10s with no alert pass due and the policy still reads kept %+v, key_provider %+v: nothing resolves a declared reference until the first alert pass, so Forget stays off with no way out on the card", v.PreviousExternalKeys, v.KeyProvider)
	}
}

func TestTheStartResolveRunsAKeptCommandOnce_1516(t *testing.T) {
	withStubbedRunCycle(t, func(*app.Service, context.Context) app.CycleReport { return app.CycleReport{} })
	ctx := context.Background()
	f, _, _, refB := externalWorld1514(t)
	kept := newCommandKey1513(t, "ok", copycrypt.Default())
	if _, err := f.b.PatchEncryptionPolicy(ctx, apicontract.EncryptionPolicyPatch{KeyProvider: &apicontract.EncryptionKeyProvider{External: &apicontract.EncryptionKeyReference{Command: kept.ref.Command}}}); err != nil {
		t.Fatalf("pointing the provider at the command: %v", err)
	}
	pointAt1514(t, f, refB, true)
	restartCustody1513(f)
	before := kept.runs(t)
	started := time.Now()
	resolved := runScheduleUntil(t, f.b, func() bool {
		v, err := f.b.EncryptionPolicy(ctx)
		return err == nil && len(v.PreviousExternalKeys) == 1 && v.PreviousExternalKeys[0].LastKeyID != "" && time.Since(started) > 500*time.Millisecond
	})
	if !resolved {
		t.Fatal("RunOnSchedule never resolved the kept command reference")
	}
	if got := kept.runs(t) - before; got != 1 {
		t.Fatalf("the serving engine ran the kept command %d times at start, want exactly once", got)
	}
	if got := f.log.String(); containsAny1516(got, "resolver.sh", string(kept.material)) {
		t.Fatalf("the start resolve wrote the command or its output to the log:\n%s", got)
	}
}

func containsAny1516(s string, subs ...string) bool {
	for _, sub := range subs {
		if sub != "" && strings.Contains(s, sub) {
			return true
		}
	}
	return false
}
