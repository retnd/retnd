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

func TestForgettingAKeptReferenceByNameTwiceLeavesTheNextOneKept_1517(t *testing.T) {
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
