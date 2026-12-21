import { describe, expect, it } from "vitest";
import type { EncryptionKey } from "@shared/types/encryption";
import { supersedable } from "./keyStates";

const key = (id: string, createdAt: string): EncryptionKey => ({
  id, status: "active", createdAt, retiredAt: null, resolvable: true, resolvability: "resolves", reason: null,
  provider: "external", bundleConfirmed: false, bundleConfirmedAt: null, bundleExportedAt: null, copiesRecording: 3
});

describe("supersedable (#1516): a key a provider in force last yielded is never offered Supersede", () => {
  it("does not offer the deployment's key because a set's own reference registered a newer one", () => {
    const deployments = key("xk-2026-11-02-a", "2026-11-02T08:00:00Z");
    const setsOwn = key("xk-2026-12-01-a", "2026-12-01T08:00:00Z");
    expect(supersedable([deployments, setsOwn], [], true, [deployments.id, setsOwn.id])).toEqual([]);
  });

  it("still offers an older key no provider yields", () => {
    const old = key("xk-2026-06-14-a", "2026-06-14T08:00:00Z");
    const current = key("xk-2026-11-02-a", "2026-11-02T08:00:00Z");
    expect(supersedable([old, current], [], true, [current.id]).map((k) => k.id)).toEqual([old.id]);
  });
});
