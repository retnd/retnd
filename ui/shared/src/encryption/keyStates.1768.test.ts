import { describe, expect, it } from "vitest";
import type { EncryptionKey, KeptReference } from "@shared/types/encryption";
import { supersedeNote } from "./keyStates";

const old: EncryptionKey = {
  id: "xk-old", status: "active", createdAt: "2026-06-14T00:00:00Z", retiredAt: null, resolvable: true, resolvability: "resolves",
  reason: null, bundleConfirmed: false, bundleConfirmedAt: null, bundleExportedAt: null, copiesRecording: 12, provider: "external",
  checkedAt: null
};
const kept = (lastKeyId: string | null): KeptReference => ({ index: 0, source: "file: /a", lastKeyId });

describe("#1768 the Supersede note says only what is true for its key", () => {
  it("claims no provider writes the key only when no provider is external", () => {
    expect(supersedeNote(old, [], false)).toBe("no longer written by any provider");
    expect(supersedeNote(old, [kept("xk-old")], false)).toBe("no longer written by any provider");
  });

  it("says a kept reference last yielded the key when a writer exists and one did", () => {
    expect(supersedeNote(old, [kept("xk-old")], true)).toBe("last yielded by a reference kept for reading");
  });

  it("says only that a newer key exists when a writer exists and nothing kept yielded this key", () => {
    expect(supersedeNote(old, [], true)).toBe("a newer active external key exists");
    expect(supersedeNote(old, [kept("xk-other"), kept(null)], true)).toBe("a newer active external key exists");
  });

  it("never claims every provider while one may still write", () => {
    for (const refs of [[], [kept("xk-old")], [kept(null)]]) {
      expect(supersedeNote(old, refs, true)).not.toContain("any provider");
    }
  });
});
