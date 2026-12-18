package main

import (
	"strings"
	"testing"

	"github.com/retnd/retnd/core/apicontract"
)

func keyWithCopies(id, status string, copies int) apicontract.EncryptionKeyStatus {
	return apicontract.EncryptionKeyStatus{
		ID: id, Status: status, Suite: "age/v1", CreatedAt: "2026-11-01T00:00:00Z",
		Resolvability: "resolves", Resolvable: true, CopiesRecording: copies,
	}
}

func printedKeys(t *testing.T, keys ...apicontract.EncryptionKeyStatus) string {
	t.Helper()
	return captureStdout(t, func() { printEncryptionKeys(apicontract.ListEncryptionKeysResponse{Keys: keys}) })
}

func TestTheKeyListPrintsTheCountAndTheWayOut_1515(t *testing.T) {
	got := printedKeys(t,
		keyWithCopies("k1", "superseded", 4),
		keyWithCopies("k2", "superseded", 7),
		keyWithCopies("k3", "active", 5),
	)
	want := "k1: superseded, suite age/v1, created 2026-11-01T00:00:00Z, resolves, no confirmed recovery bundle, 4 ACTIVE copies\n" +
		"k2: superseded, suite age/v1, created 2026-11-01T00:00:00Z, resolves, no confirmed recovery bundle, 7 ACTIVE copies\n" +
		"k3: active, suite age/v1, created 2026-11-01T00:00:00Z, resolves, no confirmed recovery bundle, 5 ACTIVE copies\n" +
		"11 ACTIVE copies are still under keys that are no longer written under (k1: 4, k2: 7).\n" +
		"To see which can move under the active key, and what that would read and write:\n" +
		"  retnd encryption reencrypt --key <id> --dry-run\n"
	if got != want {
		t.Errorf("key list printed:\n%s\nwant:\n%s", got, want)
	}
}

func TestTheKeyListPrintsZeroAndNoFooterWhenNoOldKeyHasCopies_1515(t *testing.T) {
	got := printedKeys(t, keyWithCopies("k1", "superseded", 0), keyWithCopies("k2", "active", 5))
	if !strings.Contains(got, "k1: superseded, suite age/v1, created 2026-11-01T00:00:00Z, resolves, no confirmed recovery bundle, 0 ACTIVE copies\n") {
		t.Errorf("a key nothing records does not say so:\n%s", got)
	}
	if strings.Contains(got, "reencrypt") || strings.Contains(got, "no longer written under") {
		t.Errorf("a footer for a backlog that does not exist:\n%s", got)
	}
}

func TestTheKeyListSaysOneCopyInTheSingular_1515(t *testing.T) {
	got := printedKeys(t, keyWithCopies("k1", "superseded", 1), keyWithCopies("k2", "active", 0))
	for _, want := range []string{", 1 ACTIVE copy\n", "1 ACTIVE copy is still under keys that are no longer written under (k1: 1).\n"} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in:\n%s", want, got)
		}
	}
}

func TestTheKeyListOfNoKeysSaysNoKeys_1515(t *testing.T) {
	if got := printedKeys(t); got != "no keys\n" {
		t.Errorf("an empty list printed %q, want \"no keys\"", got)
	}
}

func TestTheKeyListThroughTheDispatcherPrintsTheCountAndJSONStaysTheAPIsObject_1515(t *testing.T) {
	clearTheRoute(t)
	configPath := writeTestConfig(t)
	if code, out := runCapturing(t, "encryption", "key", "list", "--config", configPath); code != exitOK || out != "no keys\n" {
		t.Fatalf("key list on an empty store exited %d and printed %q, want \"no keys\"", code, out)
	}
	if code, out := runCapturing(t, "encryption", "key", "create", "--config", configPath); code != exitOK {
		t.Fatalf("key create exited %d: %s", code, out)
	}
	code, text := runCapturing(t, "encryption", "key", "list", "--config", configPath)
	if code != exitOK || !strings.Contains(text, ", 0 ACTIVE copies\n") || strings.Contains(text, "reencrypt") {
		t.Errorf("key list exited %d and printed:\n%s", code, text)
	}
	_, raw := runCapturing(t, "encryption", "key", "list", "--json", "--config", configPath)
	if strings.Contains(raw, "ACTIVE copies") || !strings.Contains(raw, "\"copies_recording\": 0") {
		t.Errorf("--json is no longer the API's object:\n%s", raw)
	}
}
