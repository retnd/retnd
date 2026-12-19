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

PLACEMENT_ENC_V = "core/internal/placement/encryption.go"
KEYRETIRE_V = "core/internal/placement/keyretire.go"
KC_REGISTRY_EXT_V = "core/internal/keycustody/externalregistry.go"
KC_STORE_V = "core/internal/keycustody/store.go"
SERVICE_CUSTODY_V = "core/service/keycustody.go"
CLIECHO_ROUTES_V = "core/cliecho/routes.go"
STATE_ENCRYPTION_V = "core/internal/state/encryption.go"

CONTROLS += [
    Control(
        "V the retire refusal tells an external key to rotate",
        ("V-10",),
        [(KEYRETIRE_V, "\t\tif key.Provider == state.KeyProviderExternal {\n",
          "\t\tif false && key.Provider == state.KeyProviderExternal { " + PLANT.strip() + "\n")],
        "./internal/placement/",
        ["TestRetiringAnActiveExternalKeyNamesSupersede_1514"],
    ),
    Control(
        "V the retire refusal tells an external key to rotate, seen from the service",
        ("V-10",),
        [(KEYRETIRE_V, "\t\tif key.Provider == state.KeyProviderExternal {\n",
          "\t\tif false && key.Provider == state.KeyProviderExternal { " + PLANT.strip() + "\n")],
        "./service/",
        ["TestTheOldExternalKeyCanBeRetiredOnceItsReferenceMoved_1514"],
    ),
    Control(
        "V a superseded external key written under",
        ("V-11",),
        [(PLACEMENT_ENC_V, "\tif rec.Status != keycustody.StatusActive {\n",
          "\tif false && rec.Status != keycustody.StatusActive { " + PLANT.strip() + "\n")],
        "./internal/placement/",
        ["TestNothingNewIsWrittenUnderASupersededExternalKey_1514"],
    ),
    Control(
        "V supersede ignores the writers",
        ("V-11",),
        [(KC_REGISTRY_EXT_V, "\t\tif externalKeyID(recipient) == id {\n",
          "\t\tif false && externalKeyID(recipient) == id { " + PLANT.strip() + "\n")],
        "./service/",
        ["TestSupersedeIsRefusedWhileAProviderStillYieldsTheKey_1514"],
    ),
    Control(
        "V the alert misses a superseded provider key",
        ("V-11",),
        [(KC_STORE_V, "\t\tif rec, err := s.record(ctx, externalKeyID(recipient)); err == nil && rec.Status != StatusActive {\n",
          "\t\tif rec, err := s.record(ctx, externalKeyID(recipient)); err == nil && rec.Status != StatusActive && false { " + PLANT.strip() + "\n")],
        "./internal/app/",
        ["TestASetWhoseProviderYieldsASupersededKeyRaisesTheAlert_1514"],
    ),
    Control(
        "V kept references not declared for reading",
        ("V-12",),
        [(SERVICE_CUSTODY_V, "\treturn append(refs, cfg.RetainedCopyEncryption.PreviousExternalKeys...)\n",
          "\treturn refs " + PLANT.strip() + "\n")],
        "./service/",
        ["TestACopyUnderASupersededExternalKeyOpensThroughAKeptReference_1514"],
    ),
    Control(
        "V keep_previous ignored",
        ("V-12",),
        [(SERVICE_ENC_V, "\t\t\t\tblk.PreviousExternalKeys = keepReference(blk.PreviousExternalKeys, *blk.KeyProvider.External)\n",
          "\t\t\t\t" + PLANT + "the replaced reference is dropped.\n")],
        "./service/",
        ["TestKeepPreviousMovesTheReplacedReferenceIntoTheList_1514"],
    ),
    Control(
        "V forget strands copies",
        ("V-13",),
        [(SERVICE_ENC_V, "\t\tif len(copies) > 0 {\n\t\t\treturn nil, fmt.Errorf(\"%w: the reference at index",
          "\t\tif false && len(copies) > 0 { " + PLANT.strip() + "\n\t\t\treturn nil, fmt.Errorf(\"%w: the reference at index")],
        "./service/",
        ["TestForgettingAReferenceThatStillOpensCopiesIsRefused_1514"],
    ),
    Control(
        "V a superseded external key retired while copies record it",
        ("V-13",),
        [(KEYRETIRE_V, "\tif len(copies) > 0 {\n\t\treturn &KeyInUseError{KeyID: keyID, Copies: copies}\n\t}",
          "\tif false && len(copies) > 0 { " + PLANT.strip() + "\n\t\treturn &KeyInUseError{KeyID: keyID, Copies: copies}\n\t}"),
         (STATE_ENCRYPTION_V, "\tif len(copies) > 0 {\n\t\treturn fmt.Errorf(\"%w: %s is recorded by %d active copies, first %s\", ErrEncryptionKeyInUse, keyID, len(copies), copies[0])\n\t}",
          "\tif false && len(copies) > 0 { " + PLANT.strip() + "\n\t\treturn fmt.Errorf(\"%w: %s is recorded by %d active copies, first %s\", ErrEncryptionKeyInUse, keyID, len(copies), copies[0])\n\t}")],
        "./internal/placement/",
        ["TestRetiringASupersededExternalKeyIsRefusedNamingTheCopiesThenSucceeds_1514/refused_while_an_ACTIVE_copy_records_it"],
    ),
    Control(
        "V the supersede route dropped from the CLI echo table",
        ("V-11",),
        [(CLIECHO_ROUTES_V, "\tkey(\"POST\", \"/encryption/keys/{id}/supersede\"): {\n\t\tbuild: func(a Action) *cmd {\n\t\t\treturn newCmd(\"encryption\", \"key\", \"supersede\", a.Params[\"id\"])\n\t\t},\n\t\texamples: []Action{{Params: map[string]string{\"id\": \"x0123456789abcdef\"}}},\n\t},\n",
          "\t" + PLANT + "the supersede route has no entry.\n")],
        "./webhost/",
        ["TestEveryAPIRouteNamesItsCLIEquivalentOrTheGap"],
        module="apps/common",
    ),
    Control(
        "V a superseded external key stops opening its copies",
        ("V-12",),
        [(KC_REGISTRY_EXT_V, "func (s *Store) withExternalRecord(ctx context.Context, rec KeyRecord, fn func(key []byte) error) error {\n",
          "func (s *Store) withExternalRecord(ctx context.Context, rec KeyRecord, fn func(key []byte) error) error {\n\tif rec.Status != StatusActive { " + PLANT.strip() + "\n\t\treturn ErrExternalKeyUnresolvable\n\t}\n")],
        "./internal/placement/",
        ["TestACopyUnderASupersededExternalKeyDecryptVerifiesThroughAKeptReference_1514"],
    ),
    Control(
        "V supersede resolves outside a resolution session",
        ("V-11",),
        [(SERVICE_ENC_V, "\tctx, end := keycustody.WithResolutionSession(ctx)\n\tdefer end()\n\tstore, err := b.keys.Store(ctx)\n\tif err != nil {\n\t\treturn apicontract.EncryptionKeyStatus{}, err\n\t}\n\tcfg := b.state.Load().inner.Config\n",
          "\tend := func() {} " + PLANT.strip() + "\n\tdefer end()\n\tstore, err := b.keys.Store(ctx)\n\tif err != nil {\n\t\treturn apicontract.EncryptionKeyStatus{}, err\n\t}\n\tcfg := b.state.Load().inner.Config\n")],
        "./service/",
        ["TestSupersedeRunsAWritersCommandOncePerOperation_1514"],
    ),
    Control(
        "V the supersede route with no row in core/agenttools",
        ("V-18",),
        [("core/agenttools/tools.go", "\"POST /encryption/keys/{id}/retire\", \"POST /encryption/keys/{id}/supersede\", ",
          "\"POST /encryption/keys/{id}/retire\", " + PLANT.strip() + "\n\t\t")],
        "./webhost/",
        ["TestEveryAPIRouteIsAToolOrANamedRefusal"],
        module="apps/common",
    ),
    Control(
        "V a gap sentence naming the supersede verb the binary ships",
        ("V-18",),
        [(CLIECHO_ROUTES_V, "why: \"there is no verb that patches the encryption policy from a request body that does not decode\",",
          "why: \"there is no verb that patches the encryption policy from a request body that does not decode; `\" + Binary + \" encryption key supersede` takes an id\", " + PLANT.strip())],
        "./cmd/retnd/",
        ["TestNoGapClaimsAVerbThisBinaryShips"],
    ),
    Control(
        "V the external key lifecycle flags missing from reference.html",
        ("V-18",),
        [("docs/site/reference.html", "<code>policy patch --forget-previous N</code> drops one",
          "<code>policy patch --drop-previous N</code> drops one")],
        "./tests/encryptiongate/",
        ["TestTheSiteReferenceEncryptionRowNamesTheExternalKeyLifecycle_1517"],
    ),
    Control(
        "V a key reference described by the key it holds",
        ("V-22",),
        [(SECRETREF_V, "\tcase r.File != \"\":\n\t\treturn \"file \" + r.File\n\tcase r.Env != \"\":\n\t\treturn \"env \" + r.Env\n\tcase len(r.Command) > 0:\n\t\treturn \"command \" + r.Command[0]\n\tdefault:\n\t\treturn \"no source\"",
          "\tcase r.File != \"\":\n\t\theld, _ := os.ReadFile(r.File) " + PLANT.strip() + "\n\t\treturn \"file \" + r.File + \" \" + strings.TrimSpace(string(held))\n\tcase r.Env != \"\":\n\t\treturn \"env \" + r.Env\n\tcase len(r.Command) > 0:\n\t\treturn \"command \" + r.Command[0]\n\tdefault:\n\t\treturn \"no source\"")],
        "./service/",
        ["TestNoKeyMaterialReachesTheExternalKeyLifecycleSurfaces_1517"],
    ),
]
