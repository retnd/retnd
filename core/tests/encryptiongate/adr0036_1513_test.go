package encryptiongate_test

import (
	"strings"
	"testing"
)

func TestADR0036RecordsTheSevenDispositionsAndWhatHoldsThem_1513(t *testing.T) {
	text := prose(t, repoRoot(t), "docs/adr/0036-the-encryption-cut-list-and-external-key-lifecycle.md")
	for _, want := range []string{
		"### 1. A KMS or Vault key provider: rejected as a provider",
		"### 2. Re-encryption on rotation: already built, explicit only",
		"### 3. A second cipher for kopia repositories: rejected",
		"### 4. Object-name confidentiality: rejected",
		"### 5. Scheduled decrypt-verify: rejected",
		"### 6. A key-usage audit surface: rejected",
		"### 7. Compression beside encryption: rejected",
		"## D1: one custody model",
		"## D2: the resolution session",
		"## D3: where a command's stderr may appear",
		"## D4: the external key lifecycle",
		"TestTheKeyProviderHasExactlyTwoKinds_1513",
		"TestNothingStartsAReencryptionOnItsOwn_1515",
		"V a kopia set reaches the re-encrypt selector",
		"the object key of a copy gains an encrypted suffix",
		"the automatic revalidation ceiling raised to content",
		"TestStoredSizeIsPlaintextPlusTheSuiteOverhead_1513",
		"Re-proposing any rejected item needs a new epic",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("ADR 0036 no longer says %q", want)
		}
	}
}
