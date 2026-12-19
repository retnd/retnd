import { describe, expect, it } from "vitest";
import { TOOLTIP_IDS } from "@shared/tooltips/tooltips";
import type { EncryptionKey, EncryptionPolicy, KeyProviderState } from "@shared/types/encryption";
import { holderChip, holderKey, keyStateCopy, managedWriter } from "./keyStates";

const key = (over: Partial<EncryptionKey>): EncryptionKey => ({
  id: "k", status: "active", createdAt: "2026-01-01T00:00:00Z", retiredAt: null, resolvable: true, resolvability: "resolves", reason: null,
  provider: "managed", bundleConfirmed: true, bundleConfirmedAt: null, bundleExportedAt: null, copiesRecording: 0, ...over
});

const policy = (keyProvider: KeyProviderState): Pick<EncryptionPolicy, "keyProvider"> => ({ keyProvider });
const MANAGED: KeyProviderState = { kind: "managed", source: null };
const external = (source: string, lastKeyId: string | null = "xk-2026-11-02-a"): KeyProviderState => ({ kind: "external", source, lastKeyId });

const managedActive = key({ id: "mk-2026-12-10-a", createdAt: "2026-12-10T08:00:00Z" });
const externalActive = key({ id: "xk-2026-11-02-a", provider: "external", createdAt: "2026-11-02T08:00:00Z" });

describe("holderChip (#1516): the chip says what is true for the provider in force", () => {
  it("a managed provider with an active managed key is Managed key active", () => {
    expect(holderChip(policy(MANAGED), [managedActive])).toBe("key-active");
  });

  it("a managed provider with no active managed key draws nothing", () => {
    expect(holderChip(policy(MANAGED), [])).toBeNull();
    expect(holderChip(policy(MANAGED), [{ ...managedActive, status: "superseded" }])).toBeNull();
  });

  it("no provider draws nothing", () => {
    expect(holderChip(policy({ kind: "none", source: null }), [managedActive])).toBeNull();
  });

  it.each([
    ["file /etc/retnd/keys/age-2026.txt", "key-external-file"],
    ["file: /etc/retnd/keys/age-2026.txt", "key-external-file"],
    ["env RETND_COPY_KEY", "key-external-env"],
    ["env: RETND_COPY_KEY", "key-external-env"],
    ["command /usr/local/bin/fetch-key", "key-external-command"],
    ["command: /usr/local/bin/fetch-key", "key-external-command"]
  ])("an external reference %s that resolves is %s, never the managed chip", (source, state) => {
    expect(holderChip(policy(external(source)), [managedActive, externalActive])).toBe(state);
    expect(holderChip(policy(external(source)), [externalActive])).toBe(state);
  });

  it("an external provider whose key has not been checked yet, or has no key recorded yet, is unchecked", () => {
    const unchecked = { ...externalActive, resolvable: false, resolvability: "not_checked" as const };
    expect(holderChip(policy(external("env RETND_KEY_2027")), [managedActive, unchecked])).toBe("key-external-unchecked");
    expect(holderChip(policy(external("env RETND_KEY_2027", null)), [managedActive])).toBe("key-external-unchecked");
  });

  it("an external provider whose key does not resolve is unreachable", () => {
    const missing = { ...externalActive, resolvable: false, resolvability: "unreachable" as const, reason: "the key file is missing from this host" };
    expect(holderChip(policy(external("file /etc/retnd/keys/age-2026.txt")), [missing])).toBe("key-external-unreachable");
  });

  it("a reference this build cannot classify, or that names no source, still reads as an external one and never as a file", () => {
    expect(holderChip(policy(external("vault secret/retnd")), [externalActive])).toBe("key-external");
    expect(holderChip(policy({ kind: "external", source: null, lastKeyId: externalActive.id }), [externalActive])).toBe("key-external");
  });
});

describe("holderKey (#1516): the key the header names is the one the provider in force yields", () => {
  it("managed: the active managed key", () => {
    expect(holderKey(policy(MANAGED), [managedActive, externalActive])?.id).toBe("mk-2026-12-10-a");
  });

  it("external: the newest active external key, never the managed key left Active behind it", () => {
    const older = { ...externalActive, id: "xk-2026-06-14-a", createdAt: "2026-06-14T08:00:00Z" };
    expect(holderKey(policy(external("file /x", null)), [managedActive, older, externalActive])?.id).toBe("xk-2026-11-02-a");
  });

  it("external with no external key recorded yet: nothing, not the managed key", () => {
    expect(holderKey(policy(external("file /x", null)), [managedActive])).toBeNull();
  });

  it("no provider: nothing", () => {
    expect(holderKey(policy({ kind: "none", source: null }), [managedActive])).toBeNull();
  });
});

describe("the registry entries for the holder chips (#1516)", () => {
  it("has one tooltip per chip state", () => {
    for (const id of [
      "encryption.holder.managed", "encryption.holder.external", "encryption.holder.externalFile", "encryption.holder.externalEnv", "encryption.holder.externalCommand",
      "encryption.holder.externalUnchecked", "encryption.holder.externalUnreachable"
    ]) {
      expect(TOOLTIP_IDS, id).toContain(id);
    }
  });
});

describe("keyStateCopy (#1516): an Active managed key says new copies go under it only while something writes under it", () => {
  const set = (keyProvider: KeyProviderState, effectiveKeyProvider: KeyProviderState) => ({
    backupSetId: "production/auth-config", mode: "inherit" as const, effectiveMode: "required" as const, isOverride: keyProvider.kind !== "none", keyProvider, effectiveKeyProvider
  });
  const NONE: KeyProviderState = { kind: "none", source: null };

  it("a managed provider writes under the managed key", () => {
    expect(managedWriter({ keyProvider: MANAGED, sets: [set(NONE, MANAGED)] })).toBe(true);
  });

  it("an external provider with every set inheriting it writes under no managed key", () => {
    expect(managedWriter({ keyProvider: external("file /etc/retnd/keys/age-2026.txt"), sets: [set(NONE, external("file /etc/retnd/keys/age-2026.txt"))] })).toBe(false);
    expect(managedWriter({ keyProvider: external("file /etc/retnd/keys/age-2026.txt"), sets: [] })).toBe(false);
  });

  it("an external provider with a set that names the managed key still writes under it for that set", () => {
    expect(managedWriter({ keyProvider: external("file /etc/retnd/keys/age-2026.txt"), sets: [set(MANAGED, MANAGED)] })).toBe(true);
  });

  it("an Active managed key nothing writes under says so, and keeps its old copies readable", () => {
    expect(keyStateCopy("active", false)).toBe("Nothing new is written under this key while an external key reference is in force. Copies already under it stay readable.");
  });

  it("an Active key something writes under keeps its sentence, and the other states are unchanged", () => {
    expect(keyStateCopy("active", true)).toBe("New copies are written under this key.");
    expect(keyStateCopy("active")).toBe("New copies are written under this key.");
    expect(keyStateCopy("superseded", false)).toBe("Nothing new is written under this key. Copies already under it stay readable.");
    expect(keyStateCopy("retired", false)).toBe("Out of service. No active copy records it.");
  });
});
