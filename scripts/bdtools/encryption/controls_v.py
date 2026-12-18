from typing import TYPE_CHECKING

if TYPE_CHECKING:
    from bdtools.encryption.selftest import PLANT, Control

SERVICE_ENCRYPTION_GO = "core/service/encryption.go"
KEYRETIRE_GO_V = "core/internal/placement/keyretire.go"
REENCRYPT_GO = "core/service/reencrypt.go"
KC_EXTERNAL_V = "core/internal/keycustody/external.go"
KC_SESSION_V = "core/internal/keycustody/session.go"
SECRETREF_V = "core/internal/secretref/secretref.go"
COMMANDERROR_V = "core/internal/secretref/commanderror.go"
SERVICE_ENC_V = "core/service/encryption.go"
SERVICE_REENC_V = "core/service/reencrypt.go"
CONFIG_RCE_V = "core/internal/config/retainedcopyencryption.go"
COPYCRYPT_V = "core/internal/copycrypt/copycrypt.go"
ADR_0036_V = "docs/adr/0036-the-encryption-cut-list-and-external-key-lifecycle.md"

SESSION_IGNORED_V = (KC_EXTERNAL_V,
                     "\tif s, ok := ctx.Value(sessionKey{}).(*session); ok && len(ref.Command) > 0 {",
                     "\tif s, ok := ctx.Value(sessionKey{}).(*session); false && ok && len(ref.Command) > 0 { " + PLANT.strip())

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
    Control(
        "V the resolution session never caches",
        ("V-05",),
        [SESSION_IGNORED_V],
        "./internal/placement/",
        ["TestASecondFailureIsNeverReachedInsideOneRun_1513", "TestAFailedResolutionIsNotRetriedPerCopy_1513"],
    ),
    Control(
        "V the resolution session never caches, seen from the dry run",
        ("V-05",),
        [SESSION_IGNORED_V],
        "./service/",
        ["TestACommandKeySourceRunsOncePerOperation_1513"],
    ),
    Control(
        "V the resolution session never caches, seen from custody",
        ("V-05",),
        [SESSION_IGNORED_V],
        "./internal/keycustody/",
        ["TestACommandReferenceRunsOncePerSession_1513", "TestAFailedResolutionIsCachedForTheRestOfTheSession_1513",
         "TestTwoArgumentListsForOneExecutableAreTwoEntries_1513"],
    ),
    Control(
        "V a failed resolution retried per copy",
        ("V-05",),
        [(KC_SESSION_V, "\t\te.material, e.err = material, secretref.Brief(err)\n",
          "\t\te.material, e.err = material, secretref.Brief(err)\n\t\te.lost = err != nil " + PLANT.strip() + "\n")],
        "./internal/placement/",
        ["TestAFailedResolutionIsNotRetriedPerCopy_1513"],
    ),
    Control(
        "V the key list probes an external key again",
        ("V-05",),
        [(SERVICE_ENC_V, "\tif rec.Provider == keycustody.ProviderExternal {\n\t\treason, at, checked := b.keys.lastExternalCheck(rec.ID)",
          "\tif false && rec.Provider == keycustody.ProviderExternal { " + PLANT.strip() + "\n\t\treason, at, checked := b.keys.lastExternalCheck(rec.ID)")],
        "./service/",
        ["TestTheKeyListRunsNoCommand_1513"],
    ),
    Control(
        "V a command's stderr in the brief error",
        ("V-04",),
        [(COMMANDERROR_V, "\t\t\tshort := fmt.Sprintf(\"secretref: command %s: %v (its stderr is shown by retnd encryption provider test)\", ce.Executable, ce.Cause)",
          "\t\t\tshort := full " + PLANT.strip())],
        "./internal/app/",
        ["TestACommandsStderrReachesNoDurableSurface_1513"],
    ),
    Control(
        "V a key on stderr shown by provider test",
        ("V-04",),
        [(KC_EXTERNAL_V, "func withholdKeys(text string) string {\n",
          "func withholdKeys(text string) string {\n\tif true { " + PLANT.strip() + "\n\t\treturn text\n\t}\n")],
        "./service/",
        ["TestProviderTestShowsStderrAndWithholdsAKey_1513"],
    ),
    Control(
        "V a timeout read as a resolved key",
        ("V-03",),
        [(SECRETREF_V, "\tcase ctx.Err() != nil:\n\t\treturn out, fmt.Errorf(\"secretref: command %s: killed after exceeding its %s timeout\", argv[0], commandTimeout)",
          "\tcase ctx.Err() != nil:\n\t\treturn out, nil " + PLANT.strip())],
        "./internal/secretref/",
        ["TestATimeoutIsUnresolvableNeverWeaker_1513"],
    ),
    Control(
        "V a third key provider kind",
        ("V-02",),
        [(CONFIG_RCE_V, "\tExternal *SecretSource `yaml:\"external,omitempty\"`\n}",
          "\tExternal *SecretSource `yaml:\"external,omitempty\"`\n\tKMS      *SecretSource `yaml:\"kms,omitempty\"` " + PLANT.strip() + "\n}")],
        "./internal/config/",
        ["TestTheKeyProviderHasExactlyTwoKinds_1513"],
    ),
    Control(
        "V a kopia set reaches the re-encrypt selector",
        ("V-07",),
        [(SERVICE_REENC_V, "\t\t\tif bs.Engine == model.EngineKopia || bs.Disabled {",
          "\t\t\tif (bs.Engine == model.EngineKopia && false) || bs.Disabled { " + PLANT.strip()),
         (SERVICE_ENC_V, "\tif bs.Engine == model.EngineKopia {\n\t\tout.SatisfiedBy = SatisfiedByRepository\n\t}",
          "\tif bs.Engine == model.EngineKopia && false { " + PLANT.strip() + "\n\t\tout.SatisfiedBy = SatisfiedByRepository\n\t}")],
        "./service/",
        ["TestReencryptByKeyLeavesARepositorySetsCopiesAlone_1513", "TestSetPolicyOfARepositoryEncryptedSetSaysSatisfiedByTheRepository_1296"],
    ),
    Control(
        "V the copy path compresses",
        ("V-08",),
        [(COPYCRYPT_V, "import (\n\t\"context\"\n",
          "import (\n\t\"compress/gzip\"\n\t\"context\"\n"),
         (COPYCRYPT_V, "\taw, err := suite.Seal(out, recipient)\n\tif err != nil {\n\t\treturn fail(err)\n\t}\n",
          "\tsealed, err := suite.Seal(out, recipient)\n\tif err != nil {\n\t\treturn fail(err)\n\t}\n\taw := plantedGzip{gzip.NewWriter(sealed), sealed} " + PLANT.strip() + "\n"),
         (COPYCRYPT_V, "func EncryptToStaging(",
          "type plantedGzip struct {\n\tz *gzip.Writer\n\tc io.WriteCloser\n}\n\n"
          "func (p plantedGzip) Write(b []byte) (int, error) { return p.z.Write(b) }\n\n"
          "func (p plantedGzip) Close() error {\n\tif err := p.z.Close(); err != nil {\n\t\treturn err\n\t}\n\treturn p.c.Close()\n}\n\n"
          "func EncryptToStaging(")],
        "./internal/copycrypt/",
        ["TestStoredSizeIsPlaintextPlusTheSuiteOverhead_1513"],
    ),
    Control(
        "V a disposition deleted from ADR 0036",
        ("V-01",),
        [(ADR_0036_V, "### 5. Scheduled decrypt-verify: rejected\n", "")],
        "./tests/encryptiongate/",
        ["TestADR0036RecordsTheSevenDispositionsAndWhatHoldsThem_1513"],
    ),
]
