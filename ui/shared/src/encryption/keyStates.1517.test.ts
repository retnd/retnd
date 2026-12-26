import { describe, expect, it } from "vitest";
import type { EncryptionKey, KeptReference } from "@shared/types/encryption";
import { keysRemovedWithTheBlock, referenceUnresolved } from "./keyStates";

const key = (id: string, over: Partial<EncryptionKey> = {}): EncryptionKey => ({
  id, status: "active", createdAt: "2026-06-14T00:00:00Z", retiredAt: null, resolvable: true, resolvability: "resolves",
  reason: null, bundleConfirmed: false, bundleConfirmedAt: null, bundleExportedAt: null, copiesRecording: 4, provider: "external",
  checkedAt: null, ...over
});
const kept = (lastKeyId: string | null): KeptReference => ({ index: 0, source: "file: /a", lastKeyId });
const external = (lastKeyId: string | null) => ({ keyProvider: { kind: "external" as const, source: "file: /new", lastKeyId } });

describe("#1517 a reference is unresolved when it never resolved or its key no longer does", () => {
  it("is unresolved with no last key", () => {
    expect(referenceUnresolved(kept(null), [])).toBe(true);
  });

  it("is resolved while its key resolves", () => {
    expect(referenceUnresolved(kept("xk-a"), [key("xk-a")])).toBe(false);
  });

  it("is unresolved once the key it last yielded stops resolving", () => {
    for (const resolvability of ["unreachable", "not_declared", "not_checked"] as const) {
      expect(referenceUnresolved(kept("xk-a"), [key("xk-a", { resolvability, resolvable: false })])).toBe(true);
    }
  });
});

describe("#1517 the block removes only the references it holds", () => {
  it("lists the keys the kept references and the provider last yielded, and nothing else", () => {
    const keys = [key("xk-a"), key("xk-b"), key("xk-c")];
    expect(keysRemovedWithTheBlock(external("xk-b"), [kept("xk-a")], keys).map((k) => k.id)).toEqual(["xk-a", "xk-b"]);
  });

  it("no longer lists a key whose reference was forgotten", () => {
    const keys = [key("xk-a"), key("xk-b")];
    expect(keysRemovedWithTheBlock(external("xk-b"), [], keys).map((k) => k.id)).toEqual(["xk-b"]);
  });

  it("adds the keys that do not resolve when a dropped reference cannot say what it opens", () => {
    const keys = [key("xk-a"), key("xk-gone", { resolvability: "unreachable", resolvable: false })];
    expect(keysRemovedWithTheBlock(external("xk-a"), [kept(null)], keys).map((k) => k.id)).toEqual(["xk-a", "xk-gone"]);
  });

  it("skips keys with no copy and managed keys", () => {
    const keys = [key("xk-a", { copiesRecording: 0 }), key("mk-1", { provider: "managed" })];
    expect(keysRemovedWithTheBlock(external("xk-a"), [kept("mk-1")], keys)).toEqual([]);
  });
});
