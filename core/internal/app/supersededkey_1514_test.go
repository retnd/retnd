package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/alert"
	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/keycustody"
	"github.com/retnd/retnd/core/internal/secretref"
)

func externalKeyAlertWorld1514(t *testing.T, supersede bool) (*recordingSink, string) {
	t.Helper()
	ctx := context.Background()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	material, _, err := keycustody.AgeFormat{}.Generate()
	if err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(dir, "offsite.key")
	if err := os.WriteFile(keyPath, append(append([]byte(nil), material...), '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	ref := secretref.Ref{File: keyPath}
	journal := openJournal(t)
	keyDir := filepath.Join(t.TempDir(), "keys")
	if err := os.MkdirAll(keyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	store, err := keycustody.Open(keyDir, keycustody.NewJournalRegistry(journal), keycustody.AgeFormat{})
	if err != nil {
		t.Fatal(err)
	}
	store.UseExternalRefs(func() []secretref.Ref { return []secretref.Ref{ref} })
	rec, err := store.RegisterExternal(ctx, ref, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if supersede {
		_, recipient, err := keycustody.AgeFormat{}.Generate()
		if err != nil {
			t.Fatal(err)
		}
		next := keycustody.KeyRecord{ID: "xfeedfacefeedface", Provider: keycustody.ProviderExternal, Recipient: recipient, Created: time.Now(), Status: keycustody.StatusActive, SuiteID: keycustody.AgeFormatID}
		if err := keycustody.NewJournalRegistry(journal).AddKey(ctx, next, rec.ID); err != nil {
			t.Fatal(err)
		}
	}
	bs := requiredSetWith(t, "postgres-primary", config.RetainedCopyKeyProvider{External: &config.SecretSource{File: keyPath}})
	svc, sink := keyAlertService(t, store, bs)
	svc.AlertTick(ctx)
	return sink, rec.ID
}

func TestASetWhoseProviderYieldsASupersededKeyRaisesTheAlert_1514(t *testing.T) {
	sink, id := externalKeyAlertWorld1514(t, true)
	if got := sink.countOf(alert.EncryptionKeyUnresolvable); got != 1 {
		t.Fatalf("a set whose reference yields superseded key %s raised %d ENCRYPTION_KEY_UNRESOLVABLE, want 1 (all: %v)", id, got, sink.kinds())
	}
	msg := sink.delivered[0].Message
	if !strings.Contains(msg, id) || !strings.Contains(msg, "superseded") || !strings.Contains(msg, "refused") {
		t.Errorf("the alert does not name the superseded key and the refusal: %q", msg)
	}
}

func TestASetWhoseProviderYieldsAnActiveKeyRaisesNothing_1514(t *testing.T) {
	sink, _ := externalKeyAlertWorld1514(t, false)
	if got := sink.countOf(alert.EncryptionKeyUnresolvable); got != 0 {
		t.Fatalf("a set whose reference yields an active key raised %d alert(s): %v", got, sink.kinds())
	}
}
