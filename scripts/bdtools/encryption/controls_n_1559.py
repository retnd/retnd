# #1559: recover refuses an encrypted-only copy up front, and the provider probe uses the stored digest.
# Exec'd by selftest.py, which defines Control and PLANT.

from typing import TYPE_CHECKING

if TYPE_CHECKING:
    from bdtools.encryption.selftest import PLANT, Control

RECOVER_1559 = "core/service/recover.go"
RECOVER_RUN_1559 = "core/service/recover_run.go"
RECOVER_ENC_1559 = "core/service/recover_encrypted.go"
RECOVERMANY_1559 = "core/service/recovermany.go"
RECOVERTEST_1559 = "core/service/recoverytest.go"
RESOLVE_1559 = "core/internal/recovery/export/resolve.go"
CLIMANY_1559 = "core/cmd/retnd/recovermany.go"

CONTROLS = [
    Control(
        "1559 the encrypted copy is not recognised from its record",
        ("1559",),
        [(RECOVER_1559, "\t		if ok {\n\t\t\t\tc.Encryption = &export.CopyEncryption{",
          "\t		if ok && false { " + PLANT.strip() + "\n\t\t\t\tc.Encryption = &export.CopyEncryption{")],
        "./service/",
        ["TestEveryServerSideTargetRefusesAnEncryptedOnlyCopyBeforeReadingIt_1559"],
    ),
    Control(
        "1559 the resolver treats an encrypted copy as a plaintext one",
        ("1559",),
        [(RESOLVE_1559, "\t	case c.Encryption != nil:", "\t	case c.Encryption != nil && false: " + PLANT.strip())],
        "./service/",
        ["TestEveryServerSideTargetRefusesAnEncryptedOnlyCopyBeforeReadingIt_1559"],
    ),
    Control(
        "1559 the stored digest left out of the provider checksum probe",
        ("1559",),
        [(RECOVER_RUN_1559, "\t	p.Size, p.Hash, p.HashAlg = &stored, enc.StoredHash, enc.StoredHashAlg",
          "\t	_, _ = stored, enc " + PLANT.strip())],
        "./service/",
        ["TestTheProviderChecksumProbeComparesTheCiphertextWithTheStoredDigest_1559"],
    ),
    Control(
        "1559 the printed command swaps the plaintext and stored digests",
        ("1559",),
        [(RECOVER_ENC_1559, "recoverVerb, keyFlag, e.PlaintextDigest, e.StoredDigest)",
          "recoverVerb, keyFlag, e.StoredDigest, e.PlaintextDigest) " + PLANT.strip())],
        "./service/",
        ["TestEveryServerSideTargetRefusesAnEncryptedOnlyCopyBeforeReadingIt_1559"],
    ),
    Control(
        "1559 the printed command tells an external key to use a bundle",
        ("1559",),
        [(RECOVER_ENC_1559, "\t\tkeyFlag = \"--identity <identity-file>\"",
          "\t\tkeyFlag = \"--bundle <bundle>\" " + PLANT.strip())],
        "./service/",
        ["TestEveryServerSideTargetRefusesAnEncryptedOnlyCopyBeforeReadingIt_1559"],
    ),
    Control(
        "1559 the bulk plan calls an encrypted backup unrecoverable",
        ("1559",),
        [(RECOVERMANY_1559, "\t	if re.Code == RecoveryCopyEncrypted {", "\t	if re.Code == RecoveryCopyEncrypted && false { " + PLANT.strip())],
        "./service/",
        ["TestTheBulkPlanSaysEncryptedBeforeAnythingIsReadAndNeverUnrecoverable_1559"],
    ),
    Control(
        "1559 recovering several backups exits 0 with only encrypted ones",
        ("1559",),
        [(CLIMANY_1559, "t.Failed+t.NeedsThaw+t.Quarantined+t.Unrecoverable+encryptedItems(res.Items) > 0 {",
          "t.Failed+t.NeedsThaw+t.Quarantined+t.Unrecoverable > 0 { " + PLANT.strip())],
        "./cmd/retnd/",
        ["TestSeveralBackupsThatAreOnlyEncryptedExitPartialNotZero1559"],
    ),
    Control(
        "1559 a journal error counts as a plaintext copy",
        ("1559",),
        [(RECOVER_1559, "\t		if err != nil {\n\t\t\t\treturn nil, &RecoveryError{Code: RecoveryFailed, Message: \"the journal could not say",
          "\t		if err != nil && false { " + PLANT.strip() + "\n\t\t\t\treturn nil, &RecoveryError{Code: RecoveryFailed, Message: \"the journal could not say")],
        "./service/",
        ["TestAJournalThatCannotSayWhetherACopyIsEncryptedFailsClosedWithItsOwnMessage_1559"],
    ),
    Control(
        "1559 a bad plaintext copy never mentions the encrypted one",
        ("1559",),
        [(RECOVER_1559, "\t	withAlt.Message += \"; \" + encryptedAlternativeSentence(alt.alt)",
          "\t	_ = alt " + PLANT.strip())],
        "./service/",
        ["TestABadOrMissingPlaintextCopySaysAnEncryptedOneExistsAndHowToOpenIt_1559"],
    ),
    Control(
        "1559 the recovery test reason is the whole refusal and is cut",
        ("1559",),
        [(RECOVERTEST_1559, "\t		return errors.New(encryptedTestReason(er))",
          "\t		return errors.New(encryptedCopyMessage(er)) " + PLANT.strip())],
        "./service/",
        ["TestARecoveryTestOfAnEncryptedOnlyCopyCouldNotCompleteAndNeverFails_1559"],
    ),
]
