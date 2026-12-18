package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/retnd/retnd/core/internal/alert"
	"github.com/retnd/retnd/core/internal/config"
	"github.com/retnd/retnd/core/internal/health"
	"github.com/retnd/retnd/core/internal/keycustody"
	"github.com/retnd/retnd/core/internal/obs"
	"github.com/retnd/retnd/core/internal/secretref"
)

const stderrCanary1513 = "RETND-STDERR-CANARY-1513"

type storeWithRisks1513 struct {
	*keycustody.Store
	last []health.ExternalKeyAtRisk
}

func (s *storeWithRisks1513) ExternalKeysAtRisk(ctx context.Context) ([]health.ExternalKeyAtRisk, error) {
	unreadable, err := s.UnreadableExternalKeys(ctx)
	if err != nil {
		return nil, err
	}
	var out []health.ExternalKeyAtRisk
	for id, reason := range unreadable {
		out = append(out, health.ExternalKeyAtRisk{KeyID: id, Reason: reason})
	}
	s.last = out
	return out, nil
}

func (s *storeWithRisks1513) LastExternalKeysAtRisk() []health.ExternalKeyAtRisk { return s.last }

func TestACommandsStderrReachesNoDurableSurface_1513(t *testing.T) {
	ctx := context.Background()
	stub, err := filepath.Abs(filepath.Join("..", "keycustody", "testdata", "resolver.sh"))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	material, _, err := keycustody.AgeFormat{}.Generate()
	if err != nil {
		t.Fatal(err)
	}
	keyPath := filepath.Join(dir, "identity.txt")
	if err := os.WriteFile(keyPath, append(append([]byte(nil), material...), '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	counter := filepath.Join(dir, "runs")
	runs := func() int {
		b, err := os.ReadFile(counter)
		if errors.Is(err, os.ErrNotExist) {
			return 0
		}
		if err != nil {
			t.Fatal(err)
		}
		return bytes.Count(b, []byte("\n"))
	}
	ref := secretref.Ref{Command: []string{stub, "once", counter, keyPath}}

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
	if _, err := store.RegisterExternal(ctx, ref, time.Now()); err != nil {
		t.Fatalf("control: the first run of the stub should resolve: %v", err)
	}
	keys := &storeWithRisks1513{Store: store}

	bs := requiredSetWith(t, "postgres-primary", config.RetainedCopyKeyProvider{External: &config.SecretSource{Command: ref.Command}})
	var logs bytes.Buffer
	svc := New(alertingConfig(t, testSource("production", bs)), journal, newFakeTransport(), obs.New(&logs, obs.LevelDebug))
	svc.Now = fixedNow(epoch)
	svc.Keys = keys
	sink := &recordingSink{}
	if !svc.EnableAlerts(sink) {
		t.Fatal("EnableAlerts returned false")
	}

	before := runs()
	svc.AlertTick(ctx)
	if got := runs() - before; got != 1 {
		t.Errorf("one alert tick ran the command %d times, want 1", got)
	}
	if sink.countOf(alert.EncryptionKeyUnresolvable) == 0 {
		t.Fatalf("control: no ENCRYPTION_KEY_UNRESOLVABLE was delivered for a key whose command fails (all: %v)", sink.kinds())
	}
	if len(keys.last) == 0 {
		t.Fatal("control: the alert tick did not record the external key as unreadable")
	}
	report, err := svc.BuildHealthReport(ctx, VersionInfo{})
	if err != nil {
		t.Fatal(err)
	}
	healthJSON, err := json.Marshal(report)
	if err != nil {
		t.Fatal(err)
	}

	surfaces := map[string]string{"health report": string(healthJSON), "log and feed lines": logs.String()}
	for i, a := range sink.delivered {
		surfaces["alert "+string(rune('a'+i))] = a.Message
	}
	for _, r := range keys.last {
		surfaces["health reason of "+r.KeyID] = r.Reason
	}
	for name, text := range surfaces {
		if strings.Contains(text, stderrCanary1513) {
			t.Errorf("the command's stderr reached the %s: %q", name, text)
		}
		if strings.Contains(text, strings.TrimSpace(string(material))) {
			t.Errorf("key material reached the %s", name)
		}
	}
	if _, err := secretref.Resolve(ctx, ref); err == nil || !strings.Contains(err.Error(), stderrCanary1513) {
		t.Fatalf("positive control: the stub's stderr is not in the full error provider test reads: %v", err)
	}
}
