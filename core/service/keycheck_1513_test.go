package service

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/keycustody"
)

const notResolvedYet1513 = "not resolved yet: no backup cycle or alert pass has used this key"

func restartCustody1513(f *recoveryFixture) {
	keys := NewKeyCustody(func() string { return f.b.configPath }, f.b.journal)
	keys.UseConfig(func() *config.Config { return f.b.state.Load().inner.Config })
	f.b.keys = keys
	f.b.state.Load().inner.Keys = keys
}

func listedKey1513(t *testing.T, f *recoveryFixture, rec keycustody.KeyRecord, commands ...commandKey1513) (apicontract.EncryptionKeyStatus, map[string]any) {
	t.Helper()
	before := make([]int, len(commands))
	for i, c := range commands {
		before[i] = c.runs(t)
	}
	list, err := f.b.ListEncryptionKeys(context.Background())
	if err != nil {
		t.Fatalf("ListEncryptionKeys: %v", err)
	}
	for i, c := range commands {
		if got := c.runs(t); got != before[i] {
			t.Fatalf("listing the keys ran a command (%d runs)", got-before[i])
		}
	}
	for _, k := range list.Keys {
		if k.ID != rec.ID {
			continue
		}
		raw, err := json.Marshal(k)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatal(err)
		}
		return k, m
	}
	t.Fatalf("the key list has no row for %s: %+v", rec.ID, list)
	return apicontract.EncryptionKeyStatus{}, nil
}

func requireCheckedAt1513(t *testing.T, m map[string]any) {
	t.Helper()
	at, ok := m["checked_at"].(string)
	if !ok {
		t.Fatalf("the row has no checked_at: %v", m)
	}
	parsed, err := time.Parse(time.RFC3339, at)
	if err != nil {
		t.Fatalf("checked_at %q is not RFC 3339: %v", at, err)
	}
	if age := time.Since(parsed); age < -time.Minute || age > time.Minute {
		t.Errorf("checked_at %q is %v from now, want the moment the key was resolved", at, age)
	}
}

func TestAnExternalKeyNothingHasResolvedReadsNotResolvedYet_1513(t *testing.T) {
	f, rec, first, second := commandKeyFixture1513(t, 1)
	if f.b.state.Load().inner.Alerts != nil {
		t.Fatal("control: alerting is on in this fixture")
	}
	restartCustody1513(f)

	k, m := listedKey1513(t, f, rec, first, second)
	if k.Resolvability != "not_checked" || k.Resolvable {
		t.Fatalf("a key nothing has resolved reads %q (resolvable %v), want not_checked", k.Resolvability, k.Resolvable)
	}
	if k.Reason != notResolvedYet1513 {
		t.Errorf("the not_checked reason is %q, want %q", k.Reason, notResolvedYet1513)
	}
	if _, ok := m["checked_at"]; ok {
		t.Errorf("a key nothing resolved carries checked_at: %v", m["checked_at"])
	}
}

func TestAnExternalKeyAnOperationResolvedReadsCheckedWithAlertingOff_1513(t *testing.T) {
	f, rec, first, second := commandKeyFixture1513(t, 1)
	ctx := context.Background()
	if f.b.state.Load().inner.Alerts != nil {
		t.Fatal("control: alerting is on in this fixture")
	}
	restartCustody1513(f)

	beforeSecond, beforeFirst := second.runs(t), first.runs(t)
	if _, err := f.b.PlanReencrypt(ctx, apicontract.StartReencryptRequest{KeyID: rec.ID, DestinationMedium: "other"}); err != nil {
		t.Fatalf("PlanReencrypt: %v", err)
	}
	if got := second.runs(t) - beforeSecond; got != 1 {
		t.Fatalf("the operation ran the set's command %d times, want 1", got)
	}
	if got := first.runs(t) - beforeFirst; got > 1 {
		t.Fatalf("the operation ran the deployment's command %d times, want at most 1", got)
	}

	k, m := listedKey1513(t, f, rec, first, second)
	if k.Resolvability != "resolves" || !k.Resolvable {
		t.Fatalf("a key the last operation resolved reads %q (resolvable %v, reason %q), want resolves", k.Resolvability, k.Resolvable, k.Reason)
	}
	if k.Reason != "" {
		t.Errorf("a key that resolves carries the reason %q", k.Reason)
	}
	requireCheckedAt1513(t, m)
}

func TestAnExternalKeyTheLastOperationCouldNotResolveReadsUnreachable_1513(t *testing.T) {
	breakKey := func(t *testing.T, key commandKey1513) {
		t.Helper()
		if err := os.Remove(key.ref.Command[3]); err != nil {
			t.Fatal(err)
		}
	}
	listedUnreachable := func(t *testing.T, f *recoveryFixture, rec keycustody.KeyRecord, first, second commandKey1513) {
		t.Helper()
		k, m := listedKey1513(t, f, rec, first, second)
		if k.Resolvability != "unreachable" || k.Resolvable {
			t.Fatalf("a key the last operation could not resolve reads %q (resolvable %v), want unreachable", k.Resolvability, k.Resolvable)
		}
		if k.Reason == "" || strings.Contains(k.Reason, "No such file") {
			t.Errorf("the unreachable reason is %q, want the brief one and never the resolver's stderr", k.Reason)
		}
		requireCheckedAt1513(t, m)
	}

	t.Run("an operation that reads the key", func(t *testing.T) {
		f, rec, first, second := commandKeyFixture1513(t, 1)
		restartCustody1513(f)
		req := apicontract.StartReencryptRequest{KeyID: rec.ID, DestinationMedium: "other"}
		if _, err := f.b.PlanReencrypt(context.Background(), req); err != nil {
			t.Fatalf("control: the first dry run: %v", err)
		}
		breakKey(t, second)
		_, _ = f.b.PlanReencrypt(context.Background(), req)
		listedUnreachable(t, f, rec, first, second)
	})

	t.Run("a registration", func(t *testing.T) {
		f, rec, first, second := commandKeyFixture1513(t, 1)
		restartCustody1513(f)
		ctx := context.Background()
		if _, err := f.b.keys.RegisterExternal(ctx, second.ref, time.Now()); err != nil {
			t.Fatalf("control: the first registration: %v", err)
		}
		breakKey(t, second)
		if _, err := f.b.keys.RegisterExternal(ctx, second.ref, time.Now()); err == nil {
			t.Fatal("control: a registration over a missing key file succeeded")
		}
		listedUnreachable(t, f, rec, first, second)
	})
}
