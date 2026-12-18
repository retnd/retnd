import { describe, expect, it } from "vitest";
import { FIELD_HELP } from "@shared/components/fieldHelpCopy";
import { TOOLTIPS } from "@shared/tooltips/tooltips";
import type { EncryptionKey, EncryptionPolicy, KeptReference, KeyProviderState, ReencryptPlan, SetEncryption } from "@shared/types/encryption";
import { bytes } from "@shared/utilities/format";
import { byteLines, externalWriter, holderWord, keyStateCopy, keyStateWord, keyUnresolvable, providerKeyOf, supersedable } from "./keyStates";

const key = (over: Partial<EncryptionKey>): EncryptionKey => ({
  id: "k", status: "active", createdAt: "2026-06-01T00:00:00Z", retiredAt: null, resolvable: true, resolvability: "resolves",
  reason: null, bundleConfirmed: true, bundleConfirmedAt: null, bundleExportedAt: null, copiesRecording: 0, provider: "managed",
  checkedAt: null, ...over
});
const kept = (over: Partial<KeptReference>): KeptReference => ({ index: 0, source: "file: /a", lastKeyId: null, ...over });

describe("#1516 the three words", () => {
  it("never reads a superseded key as Retired", () => {
    expect(keyStateWord("active")).toBe("Active");
    expect(keyStateWord("superseded")).toBe("Superseded");
    expect(keyStateWord("retired")).toBe("Retired");
  });

  it("draws a status this build has never heard of as the word it is", () => {
    expect(keyStateWord("quarantined" as EncryptionKey["status"])).toBe("quarantined");
  });

  it("gives each state its own sentence", () => {
    expect(keyStateCopy("active")).toBe("New copies are written under this key.");
    expect(keyStateCopy("superseded")).toBe("Nothing new is written under this key. Copies already under it stay readable.");
    expect(keyStateCopy("retired")).toBe("Out of service. No active copy records it.");
  });

  it("reads the holder from the key's provider and calls a key with no provider Managed", () => {
    expect(holderWord(key({ provider: "external" }))).toBe("External");
    expect(holderWord(key({ provider: "managed" }))).toBe("Managed");
    expect(holderWord(key({ provider: undefined }))).toBe("Managed");
  });
});

describe("#1516 not_checked is not a failure", () => {
  it("does not count an unchecked external key as unresolvable", () => {
    expect(keyUnresolvable(key({ provider: "external", resolvable: false, resolvability: "not_checked" }))).toBe(false);
  });

  it("counts an unreachable key, and ignores a retired one", () => {
    expect(keyUnresolvable(key({ resolvable: false, resolvability: "unreachable" }))).toBe(true);
    expect(keyUnresolvable(key({ status: "retired", resolvable: false, resolvability: "unreachable" }))).toBe(false);
    expect(keyUnresolvable(key({}))).toBe(false);
  });
});

describe("#1516 supersede is offered from durable state", () => {
  const old = key({ id: "xk-old", provider: "external", createdAt: "2026-06-14T00:00:00Z", copiesRecording: 12 });
  const current = key({ id: "xk-new", provider: "external", createdAt: "2026-11-02T00:00:00Z" });

  it("offers an active external key a kept reference last yielded", () => {
    expect(supersedable([old], [kept({ lastKeyId: "xk-old" })]).map((k) => k.id)).toEqual(["xk-old"]);
  });

  it("offers an active external key a newer active external key has overtaken", () => {
    expect(supersedable([old, current], []).map((k) => k.id)).toEqual(["xk-old"]);
  });

  it("never offers the only active external key, a managed key, or one already superseded", () => {
    expect(supersedable([current], []).map((k) => k.id)).toEqual([]);
    expect(supersedable([key({ id: "m", createdAt: "2026-01-01T00:00:00Z" }), key({ id: "m2" })], [kept({ lastKeyId: "m" })])).toEqual([]);
    expect(supersedable([{ ...old, status: "superseded" }, current], [kept({ lastKeyId: "xk-old" })])).toEqual([]);
  });

  it("offers every active external key when no provider, the deployment's or a set's, is an external reference", () => {
    expect(supersedable([old], [], false).map((k) => k.id)).toEqual(["xk-old"]);
    expect(supersedable([old, current], [], false).map((k) => k.id)).toEqual(["xk-old", "xk-new"]);
    expect(supersedable([old], [], true).map((k) => k.id)).toEqual([]);
    expect(supersedable([key({ id: "m" })], [], false)).toEqual([]);
  });

  it("finds an external writer in the deployment's provider or in any set's own", () => {
    const external: KeyProviderState = { kind: "external", source: "file: /etc/retnd/keys/age-2026.txt" };
    const managed: KeyProviderState = { kind: "managed", source: null };
    const none: KeyProviderState = { kind: "none", source: null };
    const set = (own: KeyProviderState, effective: KeyProviderState): SetEncryption => ({
      backupSetId: "production/auth-config", mode: "required", effectiveMode: "required", isOverride: own.kind !== "none",
      keyProvider: own, effectiveKeyProvider: effective
    });
    const policy = (keyProvider: KeyProviderState, sets: SetEncryption[] = []): EncryptionPolicy => ({ mode: "required", keyProvider, sets });
    expect(externalWriter(policy(external))).toBe(true);
    expect(externalWriter(policy(managed, [set(external, external)]))).toBe(true);
    expect(externalWriter(policy(managed, [set(none, managed)]))).toBe(false);
    expect(externalWriter(policy(none))).toBe(false);
  });

  it("names the key the provider most likely yields as the newest active external one", () => {
    expect(providerKeyOf([old, current])?.id).toBe("xk-new");
    expect(providerKeyOf([key({})])).toBeNull();
  });
});

describe("#1516 the byte lines", () => {
  const plan: ReencryptPlan = {
    copies: [],
    media: [
      { medium: "warm", bytesRead: 41_200_000_000, bytesWritten: 0 },
      { medium: "offsite-b2", bytesRead: 41_300_000_000, bytesWritten: 41_300_000_000 }
    ],
    sizesUnknown: 2
  };

  it("says what is read as stored, an upper bound on what is written, the verification read and the resume", () => {
    expect(byteLines(plan)).toEqual([
      "would read " + bytes(41_200_000_000) + " from warm (the copies as stored)",
      "would write at most " + bytes(41_300_000_000) + " to offsite-b2, and read it back once to verify it",
      "a run that resumes after an interruption reads it once more before retiring the old copy",
      "2 copies have no recorded size and are not in these totals"
    ]);
  });

  it("says a read from local disk is not egress", () => {
    const lines = byteLines({ copies: [], media: [{ medium: "local", bytesRead: 10, bytesWritten: 0 }], sizesUnknown: 0 });
    expect(lines).toEqual(["would read 10 B from local (the local copy, a read of this host's disk and not egress)"]);
  });

  it("is singular for one copy and silent for none", () => {
    expect(byteLines({ copies: [], media: [], sizesUnknown: 1 })).toEqual(["1 copy has no recorded size and is not in these totals"]);
    expect(byteLines({ copies: [], media: [], sizesUnknown: 0 })).toEqual([]);
  });

  it("never mentions money", () => {
    expect(byteLines(plan).join(" ")).not.toMatch(/[$€£]|cost|price|bill/i);
  });
});

describe("#1516 the registry and the field help", () => {
  const registry = TOOLTIPS as Record<string, { html: string; label?: string }>;

  it("has the four new registry entries, each with a label", () => {
    for (const id of ["encryption.key.supersede", "encryption.key.reencrypt", "encryption.previous.keep", "encryption.previous.forget"]) {
      expect(registry[id], id).toBeDefined();
      expect(registry[id].label, id).toBeTruthy();
      expect(registry[id].html.length, id).toBeGreaterThan(40);
    }
  });

  it("tells an operator an external key is superseded before it is retired", () => {
    expect(registry["encryption.key.retire"].html).toContain("An external key is superseded first.");
  });

  it("has a three-part field help for the keep checkbox", () => {
    const help = (FIELD_HELP as Record<string, { what: string; example: string; effect: string }>).encryptionKeepPrevious;
    expect(help.what.length).toBeGreaterThan(20);
    expect(help.example.length).toBeGreaterThan(5);
    expect(help.effect.length).toBeGreaterThan(40);
  });
});
