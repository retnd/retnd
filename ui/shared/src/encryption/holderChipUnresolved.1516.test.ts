import { describe, expect, it } from "vitest";
import type { EncryptionKey, KeyProviderState } from "@shared/types/encryption";
import { holderChip } from "./keyStates";

const resolving: EncryptionKey = {
  id: "xk-2026-06-14-a", status: "active", createdAt: "2026-06-14T08:00:00Z", retiredAt: null, resolvable: true, resolvability: "resolves", reason: null,
  provider: "external", bundleConfirmed: false, bundleConfirmedAt: null, bundleExportedAt: null, copiesRecording: 12
};

describe("holderChip (#1516): an unresolved reference", () => {
  it("reads not checked yet even when the key it falls back to resolves", () => {
    const p = { keyProvider: { kind: "external", source: "env RETND_KEY_2027", lastKeyId: null } as KeyProviderState };
    expect(holderChip(p, [resolving])).toBe("key-external-unchecked");
  });
});
