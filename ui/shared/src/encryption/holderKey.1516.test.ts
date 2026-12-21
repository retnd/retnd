import { describe, expect, it } from "vitest";
import type { EncryptionKey, EncryptionPolicy, KeyProviderState } from "@shared/types/encryption";
import { holderChip, holderKey } from "./keyStates";
import { createMockEncryption } from "./mockEncryption";

const key = (over: Partial<EncryptionKey>): EncryptionKey => ({
  id: "k", status: "active", createdAt: "2026-01-01T00:00:00Z", retiredAt: null, resolvable: true, resolvability: "resolves", reason: null,
  provider: "external", bundleConfirmed: false, bundleConfirmedAt: null, bundleExportedAt: null, copiesRecording: 0, ...over
});

const yielding = (source: string, lastKeyId: string | null) => ({ keyProvider: { kind: "external", source, lastKeyId } as KeyProviderState }) as Pick<EncryptionPolicy, "keyProvider">;

const deployments = key({ id: "xk-2026-11-02-a", createdAt: "2026-11-02T08:00:00Z", copiesRecording: 31 });
const setsOwn = key({ id: "xk-2026-12-01-a", createdAt: "2026-12-01T08:00:00Z", copiesRecording: 7 });
const replaced = key({ id: "xk-2026-06-14-a", createdAt: "2026-06-14T08:00:00Z", resolvable: false, resolvability: "unreachable", reason: "no declared reference yields it" });

describe("holderKey (#1516): the header names the key the deployment's reference last yielded", () => {
  it("names the deployment's key while a set's own reference registered a newer one", () => {
    expect(holderKey(yielding("file /etc/retnd/keys/age-2026.txt", deployments.id), [deployments, setsOwn])?.id).toBe(deployments.id);
  });

  it("names no registered key when the reference yields one no copy was written under yet", () => {
    expect(holderKey(yielding("file /etc/retnd/keys/age-2027.txt", "xk-2026-12-18-b"), [replaced])).toBeNull();
  });

  it("falls back to the newest active external key only when the engine has not resolved the reference", () => {
    expect(holderKey(yielding("file /etc/retnd/keys/age-2026.txt", null), [deployments, setsOwn])?.id).toBe(setsOwn.id);
  });
});

describe("holderChip (#1516): a replaced reference's key does not speak for the one in force", () => {
  it("is the reference's own chip when the new reference resolved, even though the replaced key is unreachable", () => {
    expect(holderChip(yielding("file /etc/retnd/keys/age-2027.txt", "xk-2026-12-18-b"), [replaced])).toBe("key-external-file");
  });

  it("follows the named key's own state when it is registered", () => {
    expect(holderChip(yielding("env RETND_KEY", replaced.id), [replaced, deployments])).toBe("key-external-unreachable");
    expect(holderChip(yielding("env RETND_KEY", deployments.id), [replaced, deployments])).toBe("key-external-env");
  });
});

describe("the mock encryption is faithful to the engine (#1516)", () => {
  it("describes a reference the way the engine's Ref.String() does", async () => {
    const m = createMockEncryption("encryption-confirmed", () => ["production/postgres-primary"]);
    await m.patchEncryptionPolicy({ keyProvider: { external: { file: "/etc/retnd/keys/age-2027.txt" } } });
    expect((await m.getEncryptionPolicy()).keyProvider.source).toBe("file /etc/retnd/keys/age-2027.txt");
    await m.patchEncryptionPolicy({ keyProvider: { external: { env: "RETND_COPY_KEY" } } });
    expect((await m.getEncryptionPolicy()).keyProvider.source).toBe("env RETND_COPY_KEY");
    await m.patchEncryptionPolicy({ keyProvider: { external: { command: ["/usr/local/bin/fetch-key", "--id", "7"] } } });
    expect((await m.getEncryptionPolicy()).keyProvider.source).toBe("command /usr/local/bin/fetch-key");
  });

  it("registers no key on a patch, and answers with the key the new reference yields", async () => {
    const m = createMockEncryption("encryption-external-replace", () => ["production/postgres-primary"]);
    const before = await m.listEncryptionKeys();
    const answer = await m.patchEncryptionPolicy({ keyProvider: { external: { file: "/etc/retnd/keys/age-2027.txt" } }, keepPrevious: true });
    const after = await m.listEncryptionKeys();
    expect(after.map((k) => k.id)).toEqual(before.map((k) => k.id));
    const named = answer.keyProvider.lastKeyId;
    expect(named).toMatch(/^xk-/);
    expect(before.map((k) => k.id)).not.toContain(named);
    expect(answer.previousExternalKeys?.[0]?.lastKeyId).toBe("xk-2026-06-14-a");
  });

  it("keeps a set's own replaced reference with the set's key, not the deployment's", async () => {
    const m = createMockEncryption("encryption-external-set", () => ["production/postgres-primary", "production/auth-config"]);
    const policy = await m.getEncryptionPolicy();
    const own = policy.sets.find((s) => s.backupSetId === "production/auth-config");
    const setKey = own?.keyProvider.lastKeyId;
    expect(setKey).toMatch(/^xk-/);
    expect(setKey).not.toBe(policy.keyProvider.lastKeyId);
    await m.setBackupSetEncryption("production", "auth-config", { mode: "required", keyProvider: { external: { file: "/etc/retnd/keys/set-2026.txt" } }, keepPrevious: true });
    const kept = (await m.getEncryptionPolicy()).previousExternalKeys ?? [];
    expect(kept).toHaveLength(1);
    expect(kept[0].source).toBe("file /etc/retnd/keys/set-2025.txt");
    expect(kept[0].lastKeyId).toBe(setKey);
  });
});
