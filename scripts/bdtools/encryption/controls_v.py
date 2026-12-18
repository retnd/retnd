# EPIC V's controls (#1511): the planted violations its matrix rows cite. Exec'd by
# selftest.py with Control and PLANT defined.

from typing import TYPE_CHECKING

if TYPE_CHECKING:
    from bdtools.encryption.selftest import PLANT, Control

SERVICE_ENCRYPTION_GO = "core/service/encryption.go"
KEYRETIRE_GO_V = "core/internal/placement/keyretire.go"
REENCRYPT_GO = "core/service/reencrypt.go"

CONTROLS = [
    Control(
        "V the backlog counted by suite",
        ("V-14",),
        [(SERVICE_ENCRYPTION_GO, "\tout.CopiesRecording = len(copies)\n",
          "\tbySuite, _ := b.journal.ActiveEncryptedCopiesBySuite(ctx)\n\tout.CopiesRecording = bySuite[out.Suite]\n\t_ = copies " + PLANT.strip() + "\n")],
        "./service/",
        ["TestTheKeyListCountsCopiesPerKeyNotPerSuite_1515"],
    ),
    Control(
        "V the retire refusal loses its way out",
        ("V-16",),
        [(KEYRETIRE_GO_V, "\treturn msg + fmt.Sprintf(\"; to move them under the active key, start with `retnd encryption reencrypt --key %s --dry-run`, which says per copy whether it can move and what it would read and write\", e.KeyID)\n",
          "\treturn msg " + PLANT.strip() + "\n")],
        "./internal/placement/",
        ["TestTheRetireRefusalNamesTheDryRun_1515"],
    ),
    Control(
        "V the dry run drops the verification read",
        ("V-16",),
        [(REENCRYPT_GO, "\tadd(c.plan.DestinationMedium, bound, bound)\n",
          "\tadd(c.plan.DestinationMedium, 0, bound) " + PLANT.strip() + "\n")],
        "./service/",
        ["TestTheDryRunStatesBytesPerMediumForBothPaths_1545"],
    ),
    Control(
        "V a rotation starts a re-encryption",
        ("V-17",),
        [(SERVICE_ENCRYPTION_GO, "\tprevious, _, _ := b.keys.Active(ctx)\n\trec, err := store.RotateTo(ctx, now(), suite)\n",
          "\tprevious, _, _ := b.keys.Active(ctx)\n\t_, _ = b.StartReencrypt(ctx, apicontract.StartReencryptRequest{KeyID: previous.ID}) " + PLANT.strip() + "\n\trec, err := store.RotateTo(ctx, now(), suite)\n")],
        "./service/",
        ["TestNothingStartsAReencryptionOnItsOwn_1515"],
    ),
]
