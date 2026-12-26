package service

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/retnd/retnd/core/internal/recovery/export"
)

const encryptedCopyDocs = "docs/recovery.md, \"When the catalog is gone and some copies are encrypted\""

var shellSafe = regexp.MustCompile("^[A-Za-z0-9_@%+=:,./-]+$")

func shellQuote(s string) string {
	if shellSafe.MatchString(s) {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

func decryptCommand(e *export.EncryptedRefusal) string {
	keyFlag := "--bundle <bundle>"
	if e.External {
		keyFlag = "--identity <identity-file>"
	}
	return fmt.Sprintf("%s encryption decrypt <object> %s --digest %s --stored-digest %s --out <file>",
		recoverVerb, keyFlag, e.PlaintextDigest, e.StoredDigest)
}

func keySentence(e *export.EncryptedRefusal) string {
	if e.External {
		return fmt.Sprintf("key %s is an external key, so it has no bundle: <identity-file> is the age identity file that the reference to it in the configuration resolves to", e.KeyID)
	}
	return fmt.Sprintf("<bundle> is the recovery bundle of key %s, which %s encryption key import --bundle <bundle> registers", e.KeyID, recoverVerb)
}

func encryptedCopyMessage(e *export.EncryptedRefusal) string {
	return fmt.Sprintf("the copy of this backup on %s is encrypted (key %s, suite %s) and %s recover does not decrypt, so nothing was read and nothing was marked damaged; "+
		"fetch the object %s from %s and open it with: %s (%s; %s)",
		e.Medium, e.KeyID, e.SuiteID, recoverVerb, shellQuote(e.Location), shellQuote(e.Medium), decryptCommand(e), encryptedCopyDocs, keySentence(e))
}

func encryptedAlternativeSentence(e *export.EncryptedRefusal) string {
	return fmt.Sprintf("this backup also has an encrypted copy on %s (key %s), which %s recover does not decrypt: fetch the object %s from %s and open it with: %s (%s; %s)",
		e.Medium, e.KeyID, recoverVerb, shellQuote(e.Location), shellQuote(e.Medium), decryptCommand(e), encryptedCopyDocs, keySentence(e))
}

func encryptedTestReason(e *export.EncryptedRefusal) string {
	return fmt.Sprintf("the copy on %s is encrypted (key %s) and recover does not decrypt it, so no test read it; see %s", e.Medium, e.KeyID, encryptedCopyDocs)
}
