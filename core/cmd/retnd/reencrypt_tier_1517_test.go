package main

import (
	"strings"
	"testing"
)

func TestTheReencryptUsageSaysATierHeldCopyIsRefusedAndWhatToRunFirst_1517(t *testing.T) {
	out := captureStderr(t, func() { _ = run(nil) })
	start := strings.Index(out, "  encryption reencrypt --suite ID")
	if start < 0 {
		t.Fatalf("the usage text has no `encryption reencrypt` entry:\n%s", out)
	}
	block := out[start:]
	if end := strings.Index(block, "POST and GET /api/v1/encryption/reencrypt"); end >= 0 {
		block = block[:end]
	}
	for _, want := range []string{"retention tier still selects", "refused", "settings patch --tier-medium NAME=MEDIUM"} {
		if !strings.Contains(block, want) {
			t.Errorf("the reencrypt usage does not say %q:\n%s", want, block)
		}
	}
}

func TestTheEncryptExistingUsageSaysATierHeldCopyIsRefusedAndWhatToRunFirst_1517(t *testing.T) {
	out := captureStderr(t, func() { _ = run(nil) })
	start := strings.Index(out, "  encryption encrypt-existing <source/backup-set>")
	if start < 0 {
		t.Fatalf("the usage text has no `encryption encrypt-existing` entry:\n%s", out)
	}
	block := out[start:]
	if end := strings.Index(block, "POST and GET /api/v1/encryption/encrypt-existing"); end >= 0 {
		block = block[:end]
	}
	for _, want := range []string{"retention tier still selects", "refused", "settings patch --tier-medium NAME=MEDIUM"} {
		if !strings.Contains(block, want) {
			t.Errorf("the encrypt-existing usage does not say %q:\n%s", want, block)
		}
	}
}
