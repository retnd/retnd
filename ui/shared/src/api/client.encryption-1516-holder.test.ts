import { afterEach, describe, expect, it, vi } from "vitest";
import { httpApi } from "./client";

const WIRE_POLICY = {
  mode: "required",
  key_provider: { kind: "external", source: "file /etc/retnd/keys/age-2027.txt", last_key_id: "xk-2026-12-18-b" },
  sets: [
    {
      backup_set_id: "src/set-1", mode: "required", effective_mode: "required", is_override: true,
      key_provider: { kind: "external", source: "file /etc/retnd/keys/set.txt", last_key_id: "xk-2026-12-01-a" },
      effective_key_provider: { kind: "external", source: "file /etc/retnd/keys/set.txt", last_key_id: "xk-2026-12-01-a" }
    },
    {
      backup_set_id: "src/set-2", mode: "inherit", effective_mode: "required", is_override: false,
      key_provider: { kind: "none" },
      effective_key_provider: { kind: "external", source: "file /etc/retnd/keys/age-2027.txt" }
    }
  ],
  suite: "age/v1",
  suite_configured: "default"
};

afterEach(() => vi.unstubAllGlobals());

describe("the key a provider last yielded, on the wire (#1516)", () => {
  it("maps last_key_id on the deployment's provider and each set's, and null where the engine sent none", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => ({ ok: true, status: 200, headers: { get: () => null }, json: async () => WIRE_POLICY })));
    const p = await httpApi.getEncryptionPolicy();
    expect(p.keyProvider.lastKeyId).toBe("xk-2026-12-18-b");
    expect(p.sets[0].keyProvider.lastKeyId).toBe("xk-2026-12-01-a");
    expect(p.sets[0].effectiveKeyProvider.lastKeyId).toBe("xk-2026-12-01-a");
    expect(p.sets[1].keyProvider.lastKeyId).toBeNull();
    expect(p.sets[1].effectiveKeyProvider.lastKeyId).toBeNull();
  });
});
