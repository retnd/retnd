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

func keyFile1517(t *testing.T, name string) string {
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

func TestForgettingAKeptReferenceByNameTwiceLeavesTheNextOneKept_1517(t *testing.T) {
	clearTheRoute(t)
	configPath := writeTestConfig(t)
	keyFile := func(name string) string { return keyFile1517(t, name) }
	first, second, current := keyFile("first.key"), keyFile("second.key"), keyFile("current.key")
	if code, out := runCapturing(t, "encryption", "policy", "patch", "--external-file", first, "--config", configPath); code != exitOK {
		t.Fatalf("pointing at %s exited %d: %s", first, code, out)
	}
	for _, p := range []string{second, current} {
		if code, out := runCapturing(t, "encryption", "policy", "patch", "--external-file", p, "--keep-previous", "--config", configPath); code != exitOK {
			t.Fatalf("pointing at %s exited %d: %s", p, code, out)
		}
	}
	forget := func(reference string) (int, apicontract.EncryptionPolicy, string) {
		code, out := runCapturing(t, "encryption", "policy", "patch", "--forget-previous", reference, "--json", "--config", configPath)
		var got apicontract.EncryptionPolicy
		_ = json.Unmarshal([]byte(out), &got)
		return code, got, out
	}
	code, got, out := forget("file " + first)
	if code != exitOK || len(got.PreviousExternalKeys) != 1 || !strings.Contains(got.PreviousExternalKeys[0].Source, second) {
		t.Fatalf("forgetting the first reference by name exited %d and kept %+v, want only the second\n%s", code, got.PreviousExternalKeys, out)
	}
	code, _, out = forget("file " + first)
	if code != exitOK {
		t.Fatalf("forgetting the same reference again exited %d, want a no-op that succeeds: %s", code, out)
	}
	_, view := runCapturing(t, "encryption", "policy", "--json", "--config", configPath)
	var after apicontract.EncryptionPolicy
	if err := json.Unmarshal([]byte(view), &after); err != nil || len(after.PreviousExternalKeys) != 1 || !strings.Contains(after.PreviousExternalKeys[0].Source, second) {
		t.Fatalf("the repeat dropped the next kept reference: %+v (%v)", after.PreviousExternalKeys, err)
	}
	code, out = runCapturing(t, "encryption", "policy", "patch", "--forget-previous", "file "+first, "--config", configPath)
	if code != exitOK || !strings.Contains(out, "not kept") {
		t.Fatalf("the repeat exited %d and said %q, want it to say the reference is not kept", code, out)
	}
}

func TestAModeChangeBesideAForgetOfAReferenceThatIsNotKeptStillHappens_1517(t *testing.T) {
	clearTheRoute(t)
	configPath := writeTestConfig(t)
	if code, out := runCapturing(t, "encryption", "policy", "patch", "--mode", "required", "--external-file", keyFile1517(t, "current.key"), "--config", configPath); code != exitOK {
		t.Fatalf("turning the policy on exited %d: %s", code, out)
	}
	code, out := runCapturing(t, "encryption", "policy", "patch", "--mode", "off", "--forget-previous", "file /not/kept.key", "--json", "--config", configPath)
	var got apicontract.EncryptionPolicy
	if err := json.Unmarshal([]byte(out), &got); code != exitOK || err != nil || got.Mode != "off" {
		t.Fatalf("--mode off beside a forget of a reference that is not kept exited %d with mode %q (%v), want the mode changed or the whole command refused\n%s", code, got.Mode, err, out)
	}
}

func TestANumberIsRefusedAsAForgetTargetWhenNoTwoReferencesShareADescription_1517(t *testing.T) {
	clearTheRoute(t)
	configPath := writeTestConfig(t)
	runCapturing(t, "encryption", "policy", "patch", "--mode", "required", "--external-file", keyFile1517(t, "first.key"), "--config", configPath)
	for _, p := range []string{keyFile1517(t, "second.key"), keyFile1517(t, "third.key")} {
		runCapturing(t, "encryption", "policy", "patch", "--external-file", p, "--keep-previous", "--config", configPath)
	}
	code, out := runCapturing(t, "encryption", "policy", "patch", "--forget-previous", "0", "--json", "--config", configPath)
	if code != exitUsage {
		t.Fatalf("--forget-previous 0 exited %d, want %d: %s", code, exitUsage, out)
	}
	_, view := runCapturing(t, "encryption", "policy", "--json", "--config", configPath)
	var after apicontract.EncryptionPolicy
	if err := json.Unmarshal([]byte(view), &after); err != nil || len(after.PreviousExternalKeys) != 2 {
		t.Fatalf("a refused number changed the kept list: %+v (%v)", after.PreviousExternalKeys, err)
	}
}
