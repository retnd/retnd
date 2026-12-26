package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/retnd/retnd/core/apicontract"
	"github.com/retnd/retnd/core/internal/keycustody"
)

func TestKeySupersedeIsAVerbAndRefusesAManagedKeyNamingRotate_1514(t *testing.T) {
	clearTheRoute(t)
	configPath := writeTestConfig(t)
	runCapturing(t, "encryption", "key", "create", "--config", configPath)
	_, listed := runCapturing(t, "encryption", "key", "list", "--json", "--config", configPath)
	var list apicontract.ListEncryptionKeysResponse
	if err := json.Unmarshal([]byte(listed), &list); err != nil || len(list.Keys) != 1 {
		t.Fatalf("key list: %v\n%s", err, listed)
	}
	code, out := runCapturing(t, "encryption", "key", "supersede", list.Keys[0].ID, "--config", configPath)
	if code != exitFailure {
		t.Fatalf("supersede of a managed key exited %d, want %d: %s", code, exitFailure, out)
	}
	if code, _ := runCapturing(t, "encryption", "key", "supersede", "--config", configPath); code != exitUsage {
		t.Errorf("supersede with no id exited %d, want %d", code, exitUsage)
	}
}

func TestPolicyPatchKeepsThePreviousExternalReference_1514(t *testing.T) {
	clearTheRoute(t)
	configPath := writeTestConfig(t)
	keyFile := func(name string) string {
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
	old, next := keyFile("old.key"), keyFile("next.key")
	if code, out := runCapturing(t, "encryption", "policy", "patch", "--external-file", old, "--config", configPath); code != exitOK {
		t.Fatalf("pointing at the old key exited %d: %s", code, out)
	}
	code, out := runCapturing(t, "encryption", "policy", "patch", "--external-file", next, "--keep-previous", "--json", "--config", configPath)
	if code != exitOK {
		t.Fatalf("patch --keep-previous exited %d: %s", code, out)
	}
	var got apicontract.EncryptionPolicy
	if err := json.Unmarshal([]byte(out), &got); err != nil {
		t.Fatalf("not the API's object: %v\n%s", err, out)
	}
	if len(got.PreviousExternalKeys) != 1 || !strings.Contains(got.PreviousExternalKeys[0].Source, old) {
		t.Fatalf("kept list = %+v, want the old file", got.PreviousExternalKeys)
	}
	code, out = runCapturing(t, "encryption", "policy", "patch", "--forget-previous", "file "+old, "--json", "--config", configPath)
	if code != exitOK {
		t.Fatalf("patch --forget-previous exited %d: %s", code, out)
	}
	var after apicontract.EncryptionPolicy
	if err := json.Unmarshal([]byte(out), &after); err != nil || len(after.PreviousExternalKeys) != 0 {
		t.Fatalf("after forget the kept list = %+v (%v)", after.PreviousExternalKeys, err)
	}
}
