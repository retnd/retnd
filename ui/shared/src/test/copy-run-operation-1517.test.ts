import { afterEach, describe, expect, it, vi } from "vitest";
import { httpApi } from "@shared/api/client";
import type { AssuranceOperationRecord } from "@shared/api/contracts";
import { feedFromRecord } from "@shared/assurance/realAssurance";

const T = "2026-12-19T01:00:00Z";

describe("#1517 a copy run read back by its operation id", () => {
  afterEach(() => { vi.unstubAllGlobals(); });

  it.each(["reencrypt", "encrypt_existing"] as const)("a %s record reads through the client", async (kind) => {
    const body = { operation_id: "op-1", kind, backup_set_id: "", state: "did_not_complete", stage: "", reason: "0 of 1 copies", started_at: T, ended_at: T, events: [] };
    vi.stubGlobal("fetch", vi.fn(async () => ({
      ok: true, status: 200, headers: { get: () => null }, json: async () => body, text: async () => JSON.stringify(body)
    })));
    await expect(httpApi.getAssuranceOperation("op-1")).resolves.toMatchObject({ kind, state: "did_not_complete" });
  });

  it.each(["reencrypt", "encrypt_existing"] as const)("the Operation page says a %s run is told in Activity rather than drawing it as a recovery", (kind) => {
    const rec: AssuranceOperationRecord = {
      operationId: "op-1", kind, backupSetId: "", state: "did_not_complete", stage: "", reason: "", startedAt: T, endedAt: T, events: []
    };
    expect(() => feedFromRecord(rec, 0)).toThrow(/Activity/);
  });
});
