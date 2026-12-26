package service

import (
	"fmt"

	"github.com/retnd/retnd/core/internal/recovery/export"
)

func encryptedCopyMessage(e *export.EncryptedRefusal) string {
	return fmt.Sprintf("the copy of this backup on %s is encrypted (key %s, suite %s) and %s recover does not decrypt, so nothing was read and nothing was marked damaged; "+
		"fetch the object %q from %s and open it with: %s encryption decrypt <object> --bundle <bundle> --digest %s --stored-digest %s --out <file> "+
		"(docs/recovery.md, \"When the catalog is gone and some copies are encrypted\"; a bundle is the recovery bundle of key %s, imported with %s encryption key import --bundle <bundle>)",
		e.Medium, e.KeyID, e.SuiteID, recoverVerb, e.Location, e.Medium, recoverVerb, e.PlaintextDigest, e.StoredDigest, e.KeyID, recoverVerb)
}
