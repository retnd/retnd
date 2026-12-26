package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/internal/keycustody"
)

func keyFile1516(t *testing.T, name string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	material, _, err := keycustody.AgeFormat{}.Generate()
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, append(material, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestThePolicyReadAsksTheServingEngine_1516(t *testing.T) {
	cliConfig := writeTestConfig(t)
	engine := startFakeEngineFor(t, cliConfig)
	engine.attach(t)
	old, next := keyFile1516(t, "old.key"), keyFile1516(t, "next.key")
	if code, out := runCapturing(t, "encryption", "policy", "patch", "--external-file", old, "--config", cliConfig); code != exitOK {
		t.Fatalf("pointing at the old key exited %d: %s", code, out)
	}
	if code, out := runCapturing(t, "encryption", "policy", "patch", "--external-file", next, "--keep-previous", "--config", cliConfig); code != exitOK {
		t.Fatalf("patch --keep-previous exited %d: %s", code, out)
	}
	code, out := runCapturing(t, "encryption", "policy", "--json", "--config", cliConfig)
	if code != exitOK {
		t.Fatalf("encryption policy exited %d: %s", code, out)
	}
	var got apicontract.EncryptionPolicy
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("not the API's object: %v\n%s", err, out)
	}
	if !slices.Contains(engine.requests(), "GET /encryption/policy") {
		t.Fatalf("encryption policy never asked the serving engine (requests %v), so it answers from a process that resolved nothing", engine.requests())
	}
	if len(got.PreviousExternalKeys) != 1 || got.PreviousExternalKeys[0].LastKeyID == "" {
		t.Fatalf("kept list = %+v, want the old reference with the key the engine saw it yield", got.PreviousExternalKeys)
	}
	if code, out := runCapturing(t, "encryption", "policy", "patch", "--forget-previous", got.PreviousExternalKeys[0].Source, "--json", "--config", cliConfig); code != exitOK {
		t.Fatalf("patch --forget-previous 0 exited %d, so the index was looked up somewhere other than the engine: %s", code, out)
	}
	if code, out := runCapturing(t, "encryption", "backup-set", cliSet, "--json", "--config", cliConfig); code != exitOK {
		t.Fatalf("encryption backup-set read exited %d: %s", code, out)
	} else {
		var set apicontract.EncryptionSetPolicy
		if err := json.Unmarshal([]byte(out), &set); err != nil || set.EffectiveKeyProvider.Kind != "external" {
			t.Fatalf("the set read answers %+v (%v), want the engine's external provider", set, err)
		}
	}
}
