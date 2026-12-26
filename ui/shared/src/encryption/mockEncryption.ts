/**
 * The mock's retained-copy encryption (EPIC N, issue #995).
 *
 * It holds state per mock instance for the reason the other settings do: a
 * write has to be visible to the next read, which is what the real route's
 * hot reload gives, and a write in one test must not reach the next.
 *
 * What it models is the contract and nothing stronger. A PATCH re-resolves
 * every set (a set that inherits follows the deployment, an override does
 * not), a key reads back as ids and timestamps, a managed key is created
 * without a bundle confirmed, and a retire of a key a copy records is refused
 * with the server's own code and a sentence naming the copies. There is no key
 * material anywhere in this file, and the bundle export saves nothing: it
 * answers a receipt, so no fixture can leak what it never held.
 */
import { RetndError } from "@shared/api/contracts";
import type { ApiErrorCode, AssuranceOperationRecord, RetndApi, ScrubStart, StorageMedium } from "@shared/api/contracts";
import type { BackupArtifact } from "@shared/types/backup";
import { keyRotateCommand } from "./encryptionCommands";
import { keysRemovedWithTheBlock, referenceUnresolved } from "./keyStates";
import type {
  CopyEncryption,
  EncryptionKey,
  EncryptionPolicy,
  EncryptionSuite,
  KeptReference,
  KeyProviderState,
  ReencryptMedium,
  ReencryptPlanCopy,
  SetEncryption
} from "@shared/types/encryption";

/** The scenarios that start with encryption configured. Everything else is
 *  the default deployment: off, no keys, plaintext copies. */
export const ENCRYPTION_SCENARIOS = [
  "encryption-on",
  "encryption-confirmed",
  "encryption-exported",
  // A copy that is encrypted, whose key resolves and whose placement holds a
  // content-class verification: the one road to Verified recoverable. Its verify
  // ends matched ("mock-decrypt-verify-passed").
  "encryption-verified",
  // The same deployment with no decrypt-verify on record, whose verify ends
  // failed closed ("mock-decrypt-verify-failed").
  "encryption-verify-failed",
  "encryption-key-missing",
  "encryption-in-use",
  // EPIC T (#1318). An active age/v1 key under a policy pinned to age/v1, so
  // choosing age-pq/v1 answers rotation_needed and the flow can be walked.
  "encryption-suite-change",
  // age/v1 deprecated (retiring in 0.9.0) and mock-retired/v1 retired, both
  // still recorded by copies; the policy and its key are on age-pq/v1. One
  // backup's copy is age/v1 and another's is age-pq/v1, on one list.
  "encryption-suite-lifecycle",
  // A 2000-character recipient-shaped string planted where a careless server
  // could put one: a suite sentence, a retired suite's reason, and a copy's
  // key id. No page may hold its tail.
  "encryption-suite-canary",
  "encryption-external-rotation",
  "encryption-external-forgettable",
  "encryption-external-stranded",
  "encryption-external-file-gone",
  "encryption-external-given-up",
  "encryption-external-file-back",
  "encryption-external-unchecked",
  "encryption-external-writer",
  "encryption-external-newer",
  "encryption-external-replace",
  "encryption-external-orphan",
  "encryption-external-managed-active",
  "encryption-external-set",
  "encryption-external-set-empty",
  "encryption-external-tier-held",
  "encryption-suite-tier-held"
] as const;

/** Scenarios whose key has a confirmed bundle. */
const CONFIRMED = new Set<string>([
  "encryption-confirmed", "encryption-verified", "encryption-verify-failed",
  "encryption-suite-change", "encryption-suite-lifecycle", "encryption-suite-canary", "encryption-suite-tier-held"
]);

const PQ = "age-pq/v1";
const AGE = "age/v1";
const RETIRED = "mock-retired/v1";

/** Shaped like a post-quantum age recipient (about 2000 characters), with a
 *  tail the canary rows look for. It is not a key and decrypts nothing. */
export const PQ_CANARY = "age1pq1" + "q".repeat(1980) + "CANARY1318TAIL";

/** The registry as the route answers it, per scenario. The sentences are
 *  placeholders of the right shape; the build prints Describe()'s own. */
function suitesFor(scenario: string): EncryptionSuite[] {
  const lifecycle = lifecycleScenario(scenario);
  const canary = scenario === "encryption-suite-canary";
  const list: EncryptionSuite[] = [
    {
      id: PQ, version: 1, status: "supported", isDefault: true,
      description: canary ? PQ_CANARY : "age v1 with a hybrid ML-KEM-768 and X25519 recipient; 128-bit security level.",
      retirementVersion: null, activeCopies: lifecycle ? 4 : 0, keys: 1
    },
    {
      id: AGE, version: 1, status: lifecycle ? "deprecated" : "supported", isDefault: false,
      description: "age v1 with an X25519 recipient; 128-bit security level.",
      retirementVersion: lifecycle ? "0.9.0" : null, activeCopies: lifecycle ? 12 : 0, keys: scenario === "encryption-suite-change" || lifecycle ? 1 : 0
    }
  ];
  if (lifecycle || canary || scenario === "encryption-suite-change") {
    list.push({
      id: RETIRED, version: 1, status: "retired", isDefault: false,
      description: canary ? PQ_CANARY : "A suite this mock retired, to draw the retired state.",
      retirementVersion: canary ? PQ_CANARY : "0.8.0", activeCopies: lifecycle ? 3 : 0, keys: lifecycle ? 1 : 0
    });
  }
  return list;
}

/** The suite a scenario's copies and policy start on. */
const startingSuite = (scenario: string) => (scenario === "encryption-suite-change" ? AGE : PQ);

export const PASSED_ID = "mock-decrypt-verify-passed";
export const FAILED_ID = "mock-decrypt-verify-failed";

const X_NEW = "xk-2026-11-02-a";
const X_OLD = "xk-2026-06-14-a";
const X_SUPERSEDED = "xk-2026-03-20-a";
const X_UNCHECKED = "xk-2026-12-17-a";
const X_SET = "xk-2026-12-01-a";
const X_SET_UNREGISTERED = "xk-2026-12-16-a";
const M_SUPERSEDED = "mk-2026-09-03-a";
const M_UNREACHABLE = "mk-2026-05-05-a";
const M_RETIRED = "mk-2026-02-11-a";
const M_LEFT_ACTIVE = "mk-2026-12-10-a";
const CURRENT_REFERENCE = "file /etc/retnd/keys/age-2026.txt";
const SET_REFERENCE = "file /etc/retnd/keys/set-2025.txt";
const SET_WITH_OWN_REFERENCE = "production/auth-config";
const OLD_REFERENCE = "file /etc/retnd/keys/age-2025.txt";
const CHECKED_AT = "2026-08-29T06:10:00Z";

const isExternalScenario = (scenario: string) => scenario.startsWith("encryption-external-");

const lifecycleScenario = (scenario: string) => scenario === "encryption-suite-lifecycle" || scenario === "encryption-suite-tier-held";

const keyOf = (id: string, over: Partial<EncryptionKey>): EncryptionKey => ({
  id, status: "active", createdAt: "2026-01-01T00:00:00Z", retiredAt: null, resolvable: true, resolvability: "resolves", reason: null,
  checkedAt: null, provider: "managed", bundleConfirmed: true, bundleConfirmedAt: "2026-01-01T01:00:00Z", bundleExportedAt: "2026-01-01T00:30:00Z",
  copiesRecording: 0, suite: AGE, ...over
});

const externalKey = (id: string, over: Partial<EncryptionKey>): EncryptionKey =>
  keyOf(id, { provider: "external", bundleConfirmed: false, bundleConfirmedAt: null, bundleExportedAt: null, checkedAt: CHECKED_AT, ...over });

function externalKeys(scenario: string): EncryptionKey[] {
  if (scenario === "encryption-external-unchecked" || scenario === "encryption-external-set-empty") {
    return [externalKey(X_UNCHECKED, {
      createdAt: "2026-12-17T08:00:00Z", resolvable: false, resolvability: "not_checked", checkedAt: null,
      reason: "not resolved yet: no backup cycle or alert pass has used this key"
    })];
  }
  if (scenario === "encryption-external-set") {
    return [
      externalKey(X_NEW, { createdAt: "2026-11-02T08:00:00Z", copiesRecording: 31 }),
      externalKey(X_SET, { createdAt: "2026-12-01T08:00:00Z", copiesRecording: 7 })
    ];
  }
  const old = externalKey(X_OLD, { createdAt: "2026-06-14T08:00:00Z", copiesRecording: 12 });
  if (scenario === "encryption-external-stranded") {
    return [
      externalKey(X_SUPERSEDED, {
        status: "superseded", createdAt: "2026-03-20T08:00:00Z", resolvable: false, resolvability: "unreachable",
        reason: "the key file is missing from this host", copiesRecording: 4
      }),
      externalKey(X_NEW, { createdAt: "2026-11-02T08:00:00Z", copiesRecording: 31 })
    ];
  }
  if (scenario === "encryption-external-file-gone" || scenario === "encryption-external-file-back") {
    return [
      externalKey(X_OLD, {
        status: "superseded", createdAt: "2026-06-14T08:00:00Z", resolvable: false, resolvability: "unreachable",
        reason: "the key file is missing from this host", copiesRecording: 12
      }),
      externalKey(X_NEW, { createdAt: "2026-11-02T08:00:00Z", copiesRecording: 31 })
    ];
  }
  if (scenario === "encryption-external-given-up") {
    return [
      keyOf("mk-2026-11-20-a", { createdAt: "2026-11-20T08:00:00Z", copiesRecording: 31 }),
      externalKey(X_OLD, {
        status: "superseded", createdAt: "2026-06-14T08:00:00Z", resolvable: false, resolvability: "unreachable",
        reason: "the key file is missing from this host", copiesRecording: 12
      })
    ];
  }
  if (scenario === "encryption-external-replace") return [old];
  if (scenario === "encryption-external-orphan") return [keyOf("mk-2026-11-20-a", { createdAt: "2026-11-20T08:00:00Z", copiesRecording: 31 }), old];
  return [
    keyOf(M_RETIRED, { status: "retired", createdAt: "2026-02-11T08:00:00Z", retiredAt: "2026-10-30T08:00:00Z" }),
    externalKey(X_SUPERSEDED, { status: "superseded", createdAt: "2026-03-20T08:00:00Z" }),
    keyOf(M_UNREACHABLE, {
      status: "superseded", createdAt: "2026-05-05T08:00:00Z", resolvable: false, resolvability: "unreachable",
      reason: "the key file is missing from this host", copiesRecording: 3
    }),
    old,
    keyOf(M_SUPERSEDED, { status: "superseded", createdAt: "2026-09-03T08:00:00Z", copiesRecording: 9 }),
    externalKey(X_NEW, { createdAt: "2026-11-02T08:00:00Z", copiesRecording: 31 }),
    ...(scenario === "encryption-external-managed-active" ? [keyOf(M_LEFT_ACTIVE, { createdAt: "2026-12-10T08:00:00Z" })] : [])
  ];
}

function keptReferences(scenario: string): KeptReference[] {
  if (scenario === "encryption-external-rotation" || scenario === "encryption-external-writer") {
    return [
      { index: 0, source: OLD_REFERENCE, lastKeyId: X_OLD },
      { index: 1, source: "env RETND_OLD_KEY", lastKeyId: null }
    ];
  }
  if (scenario === "encryption-external-stranded") {
    return [{ index: 0, source: "env RETND_OLD_KEY", lastKeyId: null }];
  }
  if (scenario === "encryption-external-file-gone" || scenario === "encryption-external-file-back") {
    return [{ index: 0, source: OLD_REFERENCE, lastKeyId: X_OLD }];
  }
  if (scenario === "encryption-external-forgettable") {
    return [
      { index: 0, source: OLD_REFERENCE, lastKeyId: X_OLD },
      { index: 1, source: "env RETND_OLD_KEY", lastKeyId: X_SUPERSEDED }
    ];
  }
  return [];
}

const WRITER_REFUSAL =
  "keycustody: a key provider still yields this key, so new copies would be written under it: backup set production/auth-config's key provider (" +
  OLD_REFERENCE + ") still yields key " + X_OLD +
  "; point it at the new key first: `retnd encryption backup-set production/auth-config --mode required --external-file NEW --keep-previous`";

const NONE: KeyProviderState = { kind: "none", source: null };
const MANAGED: KeyProviderState = { kind: "managed", source: null };
const KEY_A = "mk-2026-11-09-a";
const KEY_OLD = "mk-2026-08-14-a";

const refuse = (code: string, message: string) =>
  new RetndError({ code: code as ApiErrorCode, message, status: 409 });

const later = <T,>(v: T): Promise<T> => new Promise((r) => setTimeout(() => r(v), 120));

type MediumFacts = Pick<StorageMedium, "id" | "isLocal" | "readsRequireRestore">;

export function createMockEncryption(scenario: string, setIds: () => string[], mediums: () => MediumFacts[] = () => []) {
  const on = scenario.startsWith("encryption-");
  const ext = isExternalScenario(scenario);
  const externalProvider = ext && scenario !== "encryption-external-orphan" && scenario !== "encryption-external-given-up";
  let fileBackRefused = false;
  let mode: EncryptionPolicy["mode"] = on ? "required" : "off";
  const unresolved = scenario === "encryption-external-unchecked" || scenario === "encryption-external-set-empty";
  let providerKeyId: string | null = externalProvider ? (scenario === "encryption-external-replace" ? X_OLD : unresolved ? X_UNCHECKED : X_NEW) : null;
  let provider: KeyProviderState = on
    ? externalProvider
      ? {
          kind: "external",
          source: scenario === "encryption-external-unchecked" ? "env RETND_KEY_2027" : scenario === "encryption-external-replace" ? OLD_REFERENCE : CURRENT_REFERENCE,
          lastKeyId: unresolved ? null : providerKeyId
        }
      : MANAGED
    : NONE;
  let minted = 0;
  const yieldedBy = (r: { file: string } | { env: string } | { command: string[] }): string | null =>
    "env" in r && r.env === "EMPTY" ? null : "xk-" + new Date().toISOString().slice(0, 10) + "-" + String.fromCharCode(98 + minted++);
  const previous: KeptReference[] = keptReferences(scenario);
  let suite = ext ? AGE : startingSuite(scenario);
  let suiteConfigured = scenario === "encryption-suite-change" ? AGE : "default";
  const suites = suitesFor(scenario);
  const overrides = new Map<string, { mode: SetEncryption["mode"]; provider: KeyProviderState; keyId: string | null }>(
    scenario === "encryption-external-set"
      ? [[SET_WITH_OWN_REFERENCE, { mode: "required", provider: { kind: "external", source: SET_REFERENCE, lastKeyId: X_SET }, keyId: X_SET }]]
      : scenario === "encryption-external-set-empty"
      ? [[SET_WITH_OWN_REFERENCE, { mode: "required", provider: { kind: "external", source: SET_REFERENCE, lastKeyId: null }, keyId: X_SET_UNREGISTERED }]]
      : []
  );
  const keys: EncryptionKey[] = ext
    ? externalKeys(scenario)
    : on
    ? [
        {
          id: KEY_A, status: "active", createdAt: "2026-11-09T09:12:00Z", retiredAt: null,
          resolvable: scenario !== "encryption-key-missing", resolvability: scenario === "encryption-key-missing" ? "unreachable" : "resolves",
          reason: scenario === "encryption-key-missing" ? "the key file is not readable by this service" : null,
          bundleConfirmed: CONFIRMED.has(scenario), bundleConfirmedAt: CONFIRMED.has(scenario) ? "2026-11-09T09:31:00Z" : null,
          bundleExportedAt: CONFIRMED.has(scenario) || scenario === "encryption-exported" ? "2026-11-09T09:20:00Z" : null,
          copiesRecording: scenario === "encryption-in-use" ? 41 : 0,
          suite: startingSuite(scenario)
        },
        ...(lifecycleScenario(scenario)
          ? [{
              id: KEY_OLD, status: "superseded" as const, createdAt: "2026-08-14T08:00:00Z", retiredAt: null,
              resolvable: true, resolvability: "resolves" as const, reason: null, bundleConfirmed: true,
              bundleConfirmedAt: "2026-08-14T08:30:00Z", bundleExportedAt: "2026-08-14T08:20:00Z", copiesRecording: 12, suite: AGE
            }]
          : [])
      ]
    : [];
  const exported = new Set<string>();

  const resolveSet = (id: string): SetEncryption => {
    const o = overrides.get(id);
    const effMode = o && o.mode !== "inherit" ? o.mode : mode;
    return {
      backupSetId: id,
      mode: o ? o.mode : "inherit",
      effectiveMode: effMode,
      isOverride: o !== undefined,
      keyProvider: o ? o.provider : NONE,
      effectiveKeyProvider: o && o.provider.kind !== "none" ? o.provider : provider
    };
  };
  const policy = (): EncryptionPolicy => ({
    mode, keyProvider: provider, sets: setIds().map(resolveSet), suite, suiteConfigured,
    ...(previous.length > 0 ? { previousExternalKeys: structuredClone(previous) } : {})
  });
  const activeUnder = (id: string) => keys.some((k) => k.status === "active" && k.suite === id);
  const key = (id: string) => {
    const k = keys.find((x) => x.id === id);
    if (!k) throw new RetndError({ code: "ENCRYPTION_KEY_NOT_FOUND", message: "There is no managed key " + id + ".", status: 404 });
    return k;
  };

  const methods: Pick<
    RetndApi,
    | "getEncryptionPolicy" | "patchEncryptionPolicy" | "resetEncryptionPolicy" | "setBackupSetEncryption"
    | "clearBackupSetEncryption" | "listEncryptionKeys" | "createEncryptionKey" | "rotateEncryptionKey"
    | "retireEncryptionKey" | "supersedeEncryptionKey" | "exportRecoveryBundle" | "confirmRecoveryBundle" | "testEncryptionProvider"
    | "listEncryptionCopies" | "startDecryptVerify" | "listEncryptionSuites" | "planReencrypt" | "startReencrypt"
  > = {
    getEncryptionPolicy: () => later(policy()),
    patchEncryptionPolicy: (patch) => {
      if (patch.mode === undefined && patch.keyProvider === undefined && patch.suite === undefined && patch.forgetPrevious === undefined) {
        return Promise.reject(new RetndError({ code: "INVALID_REQUEST", message: "A policy change names a mode, a key provider, a suite or a kept reference to forget.", status: 400 }));
      }
      if (patch.forgetPrevious !== undefined) {
        const kept = previous.find((r) => r.index === patch.forgetPrevious?.index);
        if (!kept || kept.source !== patch.forgetPrevious.source) {
          return Promise.reject(new RetndError({ code: "INVALID_REQUEST", message: "No kept reference at index " + patch.forgetPrevious.index + " has that description; read the policy again.", status: 400 }));
        }
        const holder = kept.lastKeyId ? keys.find((k) => k.id === kept.lastKeyId) : undefined;
        const unresolved = referenceUnresolved(kept, keys);
        if (holder && holder.copiesRecording > 0 && !unresolved) {
          return Promise.reject(refuse(
            "ENCRYPTION_KEY_IN_USE",
            "keycustody: the reference at index " + kept.index + " (" + kept.source + ") still opens " + holder.copiesRecording + " ACTIVE copies under key " + holder.id +
              "; move them first with `retnd encryption reencrypt --key " + holder.id + " --dry-run`, or keep it"
          ));
        }
        if (unresolved) {
          const giveUp = patch.forgetPrevious.giveUpKeys ?? [];
          if (scenario === "encryption-external-file-back" && giveUp.length > 0 && !fileBackRefused) {
            fileBackRefused = true;
            return Promise.reject(refuse("ENCRYPTION_KEY_IN_USE", "keycustody: key " + giveUp[0] + " was unreachable when you were asked and its reference opens it again now, so it was not given up; if you still want to give those copies up, repeat the command"));
          }
          const stranded = keys.filter((k) => k.provider === "external" && k.copiesRecording > 0 && k.resolvability !== "resolves" && !giveUp.includes(k.id));
          if (stranded.length > 0) {
            return Promise.reject(refuse(
              "ENCRYPTION_KEY_IN_USE",
              "keycustody: " + stranded.map((k) => "key " + k.id + ", " + k.copiesRecording + " ACTIVE copies").join("; ") + "; " + kept.source +
                " does not resolve, so what it opens cannot be counted, and no reference that resolves opens them. Give them up for good by repeating with --give-up-copies-of " +
                stranded.map((k) => k.id).join(",")
            ));
          }
        }
        previous.splice(previous.indexOf(kept), 1);
        previous.forEach((r, i) => { r.index = i; });
        return later(policy());
      }
      if (patch.keepPrevious && provider.kind !== "external") {
        return Promise.reject(new RetndError({
          code: "INVALID_REQUEST",
          message: "keep_previous keeps the external reference a new provider replaces, and the current provider is not an external reference.",
          status: 400
        }));
      }
      if (patch.suite !== undefined && patch.suite !== "default") {
        const named = suites.find((x) => x.id === patch.suite);
        // The words Validate gives a hand-edited config.yaml (T1.4).
        if (!named) {
          return Promise.reject(new RetndError({ code: "INVALID_REQUEST", message: "retained_copy_encryption: suite " + patch.suite + " is not a suite this build knows.", status: 400 }));
        }
        if (named.status === "retired") {
          return Promise.reject(new RetndError({ code: "INVALID_REQUEST", message: "retained_copy_encryption: suite " + patch.suite + " is retired; it reads and never writes.", status: 400 }));
        }
      }
      const nextKeyId = patch.keyProvider ? ("managed" in patch.keyProvider ? null : yieldedBy(patch.keyProvider.external)) : providerKeyId;
      const nextProvider: KeyProviderState = patch.keyProvider
        ? "managed" in patch.keyProvider
          ? MANAGED
          : { kind: "external", source: describeReference(patch.keyProvider.external), lastKeyId: nextKeyId }
        : provider;
      const nextMode = patch.mode ?? mode;
      // The words a hand-edited config.yaml gets: required with no provider.
      if (nextMode === "required" && nextProvider.kind === "none") {
        return Promise.reject(new RetndError({
          code: "INVALID_REQUEST",
          message: "retained_copy_encryption: mode required needs a key_provider (a managed key or an external reference).",
          status: 400
        }));
      }
      if (patch.keepPrevious && provider.kind === "external" && provider.source) previous.push({ index: previous.length, source: provider.source, lastKeyId: providerKeyId });
      providerKeyId = nextKeyId;
      mode = nextMode;
      provider = nextProvider;
      if (patch.suite !== undefined) {
        suiteConfigured = patch.suite;
        suite = patch.suite === "default" ? (suites.find((x) => x.isDefault)?.id ?? PQ) : patch.suite;
        // The patch never rotates: it says so, with the command, and writes
        // nothing to the key store (T1.5).
        if (mode === "required" && provider.kind === "managed" && !activeUnder(suite)) {
          return later({ ...policy(), rotationNeeded: true, rotateCommand: keyRotateCommand(suite) });
        }
        return later({ ...policy(), rotationNeeded: false, rotateCommand: null });
      }
      return later(policy());
    },
    resetEncryptionPolicy: (req) => {
      const giveUp = req?.giveUpKeys ?? [];
      const atStake = keysRemovedWithTheBlock({ keyProvider: provider }, previous, keys).filter((k) => !giveUp.includes(k.id));
      if (atStake.length > 0) {
        return Promise.reject(refuse(
          "ENCRYPTION_KEY_IN_USE",
          "keycustody: " + atStake.map((k) => "key " + k.id + ", " + k.copiesRecording + " ACTIVE copies").join("; ") +
            "; a reference still opens them. Give them up for good by repeating with --give-up-copies-of " + atStake.map((k) => k.id).join(",")
        ));
      }
      mode = "off";
      provider = NONE;
      providerKeyId = null;
      return later(policy());
    },
    setBackupSetEncryption: (source, set, o) => {
      const id = source + "/" + set;
      const keyId = o.keyProvider && "external" in o.keyProvider ? yieldedBy(o.keyProvider.external) : null;
      const p: KeyProviderState = o.keyProvider
        ? "managed" in o.keyProvider ? MANAGED : { kind: "external", source: describeReference(o.keyProvider.external), lastKeyId: keyId }
        : NONE;
      const current = overrides.get(id);
      const own = current?.provider;
      if (o.keepPrevious) {
        if (!own || own.kind !== "external" || !own.source || p.kind === "none") {
          return Promise.reject(new RetndError({
            code: "INVALID_REQUEST",
            message: "keep_previous keeps the external reference a new key_provider replaces, and this set's own provider is not one.",
            status: 400
          }));
        }
        const replaced = own.source;
        if (!previous.some((r) => r.source === replaced)) previous.push({ index: previous.length, source: replaced, lastKeyId: current?.keyId ?? null });
      }
      overrides.set(id, { mode: o.mode, provider: p, keyId });
      return later(resolveSet(id));
    },
    clearBackupSetEncryption: (source, set) => {
      overrides.delete(source + "/" + set);
      return later(resolveSet(source + "/" + set));
    },
    listEncryptionKeys: () => later(structuredClone(keys)),
    createEncryptionKey: (forSuite) => {
      if (keys.some((k) => k.status === "active")) {
        return Promise.reject(refuse("ENCRYPTION_KEY_STATE", "A managed key is already active; rotate it to make a new one."));
      }
      const k: EncryptionKey = {
        id: "mk-2026-11-10-a", status: "active", createdAt: new Date().toISOString(), retiredAt: null,
        resolvable: true, resolvability: "resolves", reason: null, bundleConfirmed: false, bundleConfirmedAt: null, bundleExportedAt: null, copiesRecording: 0,
        suite: forSuite ?? suite
      };
      keys.push(k);
      return later(structuredClone(k));
    },
    rotateEncryptionKey: (forSuite) => {
      // Across suites, the old active key is superseded in the same write (T1.5).
      for (const k of keys) if (k.status === "active") k.status = "superseded";
      const k: EncryptionKey = {
        id: "mk-2026-11-10-b" + keys.length, status: "active", createdAt: new Date().toISOString(), retiredAt: null,
        resolvable: true, resolvability: "resolves", reason: null, bundleConfirmed: false, bundleConfirmedAt: null, bundleExportedAt: null, copiesRecording: 0,
        suite: forSuite ?? suite
      };
      keys.push(k);
      return later(structuredClone(k));
    },
    retireEncryptionKey: (id) => {
      let k: EncryptionKey;
      try {
        k = key(id);
      } catch (e) {
        return Promise.reject(e);
      }
      if (k.status === "active" && k.provider === "external") {
        return Promise.reject(refuse(
          "ENCRYPTION_KEY_IN_USE",
          "placement: key " + id + " is an external key that is still active; supersede it first: `retnd encryption key supersede " + id + "`"
        ));
      }
      if (k.status === "active") {
        return Promise.reject(refuse("ENCRYPTION_KEY_STATE", "Key " + id + " is the active key. Rotate first, then retire it."));
      }
      if (scenario === "encryption-in-use") {
        return Promise.reject(refuse(
          "ENCRYPTION_KEY_IN_USE",
          "Cannot retire " + id + ": 41 copies still need it, among them production/postgres-primary/postgres-prod-20261108.dump.zst on offsite_s3."
        ));
      }
      if (ext && k.copiesRecording > 0) {
        return Promise.reject(refuse(
          "ENCRYPTION_KEY_IN_USE",
          "placement: key in use: refusing to retire key " + id + ", " + k.copiesRecording + " ACTIVE copies still record it: production/postgres-primary/postgres-prod-20260810.dump.zst on offsite_s3" +
            (k.copiesRecording > 1 ? ", and " + (k.copiesRecording - 1) + " more" : "") +
            "; to move them under the active key, start with `retnd encryption reencrypt --key " + id + " --dry-run`, which says per copy whether it can move and what it would read and write"
        ));
      }
      k.status = "retired";
      k.retiredAt = new Date().toISOString();
      return later(structuredClone(k));
    },
    supersedeEncryptionKey: (id) => {
      let k: EncryptionKey;
      try {
        k = key(id);
      } catch (e) {
        return Promise.reject(e);
      }
      if (k.provider !== "external") {
        return Promise.reject(refuse(
          "ENCRYPTION_KEY_STATE",
          "keycustody: a managed key is superseded by a rotation, not by supersede: " + id + " is a managed key, and `retnd encryption key rotate` supersedes a managed key"
        ));
      }
      if (k.status === "retired") {
        return Promise.reject(refuse("ENCRYPTION_KEY_STATE", "keycustody: the key is not in a state that can be superseded: " + id + " was retired at " + k.retiredAt));
      }
      if ((scenario === "encryption-external-writer" || scenario === "encryption-external-newer") && id === X_OLD) return Promise.reject(refuse("ENCRYPTION_KEY_IN_USE", WRITER_REFUSAL));
      if (id === providerKeyId) {
        return Promise.reject(refuse(
          "ENCRYPTION_KEY_IN_USE",
          "keycustody: a key provider still yields this key, so new copies would be written under it: the deployment's key provider (" + provider.source + ") still yields key " + id +
            "; point it at the new key first: `retnd encryption policy patch --external-file NEW --keep-previous`"
        ));
      }
      k.status = "superseded";
      return later(structuredClone(k));
    },
    exportRecoveryBundle: (id) => {
      key(id);
      exported.add(id);
      key(id).bundleExportedAt = new Date().toISOString();
      return later({ keyId: id, digest: "ab".repeat(32), fileName: "retnd-recovery-bundle-" + id + ".json" });
    },
    confirmRecoveryBundle: (id) => {
      let k: EncryptionKey;
      try {
        k = key(id);
      } catch (e) {
        return Promise.reject(e);
      }
      if (!exported.has(id) && key(id).bundleExportedAt === null) {
        return Promise.reject(refuse("ENCRYPTION_KEY_STATE", "Key " + id + " has no exported bundle to confirm. Export one first."));
      }
      k.bundleConfirmed = true;
      k.bundleConfirmedAt = new Date().toISOString();
      return later(structuredClone(k));
    },
    testEncryptionProvider: (req) => {
      if ("managedKeyId" in req) {
        const k = keys.find((x) => x.id === req.managedKeyId);
        return later(k
          ? { state: k.resolvability === "not_checked" ? ("not_declared" as const) : k.resolvability, source: "managed key " + k.id, reason: k.reason }
          : { state: "not_declared" as const, source: "managed key " + req.managedKeyId, reason: null });
      }
      const source = describeReference(req.external) ?? "";
      return later("env" in req.external && req.external.env === "EMPTY"
        ? { state: "unreachable" as const, source, reason: "the variable is set to an empty value" }
        : { state: "resolves" as const, source, reason: null });
    },
    listEncryptionCopies: () => {
      const copies: CopyEncryption[] = [{
        medium: "local", encrypted: false, format: null, formatVersion: null, keyId: null,
        keyResolvable: null, storedDigestAlgorithm: null, storedSize: null, storedDigest: null, plaintextDigest: null
      }];
      if (on) {
        copies.push({
          medium: "offsite_s3", encrypted: true, format: copySuite(scenario, "offsite_s3"), formatVersion: 1,
          keyId: scenario === "encryption-suite-canary" ? PQ_CANARY : scenario === "encryption-key-missing" || lifecycleScenario(scenario) ? KEY_OLD : KEY_A,
          keyResolvable: scenario !== "encryption-key-missing",
          storedDigestAlgorithm: "sha256", storedSize: 14_200_000_000,
          storedDigest: "sha256:f17c0de1", plaintextDigest: "sha256:a04b7e22"
        });
      }
      return later(copies);
    },
    startDecryptVerify: (req): Promise<ScrubStart> => {
      if (scenario === "encryption-key-missing") {
        return Promise.reject(refuse("ENCRYPTION_KEY_UNRESOLVABLE", "Key " + KEY_OLD + " does not resolve (the key file is not readable by this service). Nothing was read."));
      }
      // The id decides how the run reads back (encryptionOperationRecord): the
      // two verified scenarios end, every other leaves the run unknown to the
      // record, which the dialog draws as still running.
      const operationId =
        scenario === "encryption-verified" ? PASSED_ID : scenario === "encryption-verify-failed" ? FAILED_ID : "mock-decrypt-verify";
      return later({ backupSetId: req.artifactId.split("/").slice(0, 2).join("/"), operationId });
    },
    listEncryptionSuites: () => later(structuredClone(suites)),
    planReencrypt: (req) => {
      const onto = (from: string, to: string, holds: readonly string[]): Pick<ReencryptPlanCopy, "refusal" | "reason"> | null => {
        if (to === from || holds.includes(to)) {
          return { refusal: "same_medium", reason: "same medium only: " + to + " already holds this backup, and a copy is never rewritten in place" };
        }
        const m = mediums().find((x) => x.id === to);
        if (m?.isLocal) return { refusal: "destination_unverifiable", reason: "local disk is plaintext by design, so an encrypted copy has to go to a medium" };
        if (m?.readsRequireRestore) {
          return { refusal: "destination_unverifiable", reason: to + " is an archive storage class, and nothing weaker than a completed decrypt-verify may stand in for content" };
        }
        return null;
      };
      const verdict = (from: string, holds: readonly string[]): Pick<ReencryptPlanCopy, "to" | "refusal" | "reason"> => {
        if (req.to) {
          const r = onto(from, req.to, holds);
          return { to: req.to, refusal: r?.refusal ?? null, reason: r?.reason ?? null };
        }
        const candidates = mediums().filter((m) => !m.isLocal && m.id !== from).map((m) => m.id);
        if (candidates.length === 0) {
          return {
            to: null, refusal: "no_destination",
            reason: "this copy is on " + from + " and re-encryption needs a second storage medium to write the new copy to: none other is configured, and local disk never takes a re-encrypted copy"
          };
        }
        const taker = candidates.find((id) => onto(from, id, holds) === null);
        if (taker) return { to: taker, refusal: null, reason: null };
        const first = onto(from, candidates[0], holds);
        return { to: candidates[0], refusal: first?.refusal ?? null, reason: first?.reason ?? null };
      };
      const heldByTier = (artifactId: string, keyId: string, v: Pick<ReencryptPlanCopy, "to" | "refusal" | "reason">) =>
        (scenario === "encryption-external-tier-held" || scenario === "encryption-suite-tier-held") && v.refusal === null && v.to !== null
          ? {
              to: v.to,
              refusal: "tier_still_selects",
              reason:
                "placement: a retention tier still selects the copy on its medium: a retention tier still selects the copy of " + artifactId +
                ' on "offsite_s3" (the daily tier selects it (both) and its medium is "offsite_s3"), so a run would write and verify the new copy ' +
                "and then be refused the old copy's delete, and key " + keyId + " would count no ACTIVE copy while that tier still reads under it; " +
                'point that tier at "' + v.to + '" first (retnd settings patch --tier-medium NAME=' + v.to +
                ", or retnd backup-set retention for a set with its own chain), then run this again"
            }
          : v;
      if (req.key) {
        const k = keys.find((x) => x.id === req.key);
        const n = k?.copiesRecording ?? 0;
        const unknown = Math.min(2, n);
        const moved = new Map<string, { read: number; written: number }>();
        const copies: ReencryptPlanCopy[] = Array.from({ length: n }, (_, i) => {
          const artifactId = "production/postgres-primary/postgres-prod-202608" + String(10 + i) + ".dump.zst";
          const v = heldByTier(artifactId, req.key ?? "", verdict("offsite_s3", []));
          const to = v.to;
          const sized = i < n - unknown;
          if (sized && to !== null && v.refusal === null) {
            const size = 4_000_000_000 + i * 120_000_000;
            const stored = size + Math.ceil(size / 65536) * 16 + 4096;
            const prior = moved.get(to) ?? { read: 0, written: 0 };
            moved.set(to, { read: prior.read + stored, written: prior.written + stored });
          }
          return {
            artifactId,
            medium: "offsite_s3", suite: k?.suite ?? AGE, keyId: req.key ?? "", ...v
          };
        });
        const source = [...moved.values()].reduce((sum, m) => sum + m.read, 0);
        const media: ReencryptMedium[] = [
          { medium: "offsite_s3", bytesRead: source, bytesWritten: 0 },
          ...[...moved.entries()].map(([medium, m]) => ({ medium, bytesRead: m.written, bytesWritten: m.written }))
        ];
        return later({ copies, media: n === 0 ? [] : media, sizesUnknown: unknown });
      }
      const under = suites.find((x) => x.id === req.suite);
      const n = under?.activeCopies ?? 0;
      const key = req.suite === AGE ? KEY_OLD : "mk-2026-05-02-a";
      const proposed = mediums().find((m) => !m.isLocal && m.id !== "offsite_s3")?.id;
      const copies: ReencryptPlanCopy[] = Array.from({ length: n }, (_, i) => ({
        artifactId: "production/postgres-primary/postgres-prod-202608" + String(10 + i) + ".dump.zst",
        medium: "offsite_s3", suite: req.suite ?? "", keyId: key,
        ...heldByTier(
          "production/postgres-primary/postgres-prod-202608" + String(10 + i) + ".dump.zst", key,
          verdict("offsite_s3", scenario !== "encryption-suite-tier-held" && req.suite === AGE && i >= n - 2 && proposed ? [proposed] : [])
        )
      }));
      return later({ copies, media: [], sizesUnknown: 0 });
    },
    startReencrypt: (req) => {
      if (!req.to) return Promise.reject(new RetndError({ code: "INVALID_REQUEST", message: "A re-encryption names the medium the new copies go to.", status: 400 }));
      return later({ backupSetId: "production/postgres-primary", operationId: req.key ? "mock-reencrypt-key" : "mock-reencrypt" });
    }
  };
  return methods;
}

/** A reference as it reads back: a description, never something parseable. */
function describeReference(r: { file: string } | { env: string } | { command: string[] }): KeyProviderState["source"] {
  if ("file" in r) return "file " + r.file;
  if ("env" in r) return "env " + r.env;
  return "command " + (r.command[0] ?? "");
}

/**
 * The placements of a backup as the list and the detail routes carry them in
 * an encryption scenario: the off-site copy is encrypted under the scenario's
 * key, and the local copy sends no encryption field at all, as a plaintext copy
 * does on the wire. Any other scenario is returned as it came.
 */
export function overlayEncryption(scenario: string, a: BackupArtifact): BackupArtifact {
  if (!scenario.startsWith("encryption-")) return a;
  const missing = scenario === "encryption-key-missing";
  return {
    ...a,
    placements: a.placements.map((p) =>
      p.medium === "local"
        ? p
        : {
            ...p, encrypted: true,
            // In the lifecycle scenario the age/v1 copy records the old age/v1
            // key; every other copy records the scenario's active key.
            encryptionKeyId: isExternalScenario(scenario) ? X_NEW : scenario === "encryption-suite-canary" ? PQ_CANARY : missing || (lifecycleScenario(scenario) && p.medium === "offsite_s3") ? KEY_OLD : KEY_A,
            encryptionKeyResolvable: !missing,
            encryptionSuite: copySuite(scenario, p.medium),
            // The only copy with a decrypt-verify on record: a content class with a time.
            ...(scenario === "encryption-verified" ? { verificationClass: "content" as const, verifiedAt: "2026-08-28T02:07:31+02:00" } : {})
          }
    )
  };
}

/**
 * The durable record of the two decrypt-verify runs this mock can end, read by
 * id the way the real route reads one back. One passed, one failed closed with
 * the engine's kind of reason. Any other id is not here (undefined), so a run
 * the mock started under another scenario is still being looked for.
 */
export function encryptionOperationRecord(operationId: string): AssuranceOperationRecord | undefined {
  if (operationId !== PASSED_ID && operationId !== FAILED_ID) return undefined;
  const passed = operationId === PASSED_ID;
  return {
    operationId, kind: "scrub", backupSetId: "production/postgres-primary",
    state: passed ? "passed" : "failed", stage: passed ? "complete" : "",
    reason: passed ? "" : "authentication failed at chunk 412 of 9811",
    startedAt: "2026-08-29T06:14:00+02:00", endedAt: "2026-08-29T06:15:00+02:00", events: []
  };
}

/** The suite a scenario's copy on a medium was written under. In the
 *  lifecycle scenario the off-site copies are the old age/v1 ones and the
 *  cold copies the new age-pq/v1 ones, so one list shows both. */
function copySuite(scenario: string, medium: string): string {
  if (lifecycleScenario(scenario)) return medium === "offsite_s3" ? AGE : PQ;
  return startingSuite(scenario);
}
