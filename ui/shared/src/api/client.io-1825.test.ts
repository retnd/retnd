import { afterEach, describe, expect, it, vi } from "vitest";
import { httpApi } from "./client";

const ok = (body: unknown) => vi.fn().mockResolvedValue({ ok: true, status: 200, headers: new Headers(), json: async () => body });

afterEach(() => { vi.unstubAllGlobals(); });

describe("#1825 the client's wire for priority, read rate and budget", () => {
  it("reads them off the settings document, and leaves them absent when the server does not say", async () => {
    vi.stubGlobal("fetch", ok({ configured: true, priority: "integrity", scrub: { cadence_seconds: 604800, strategy: "auto", max_read_rate: 41943040, read_budget_per_day: 0 } }));
    const s = await httpApi.getAssuranceSettings();
    expect(s.priority).toBe("integrity");
    expect(s.scrub.maxReadRate).toBe(41943040);
    expect(s.scrub.readBudgetPerDay).toBe(0);

    vi.stubGlobal("fetch", ok({ configured: false, scrub: { cadence_seconds: 604800, strategy: "auto" } }));
    const old = await httpApi.getAssuranceSettings();
    expect(old.priority).toBeUndefined();
    expect(old.scrub.maxReadRate).toBeUndefined();
    expect(old.scrub.readBudgetPerDay).toBeUndefined();
  });

  it("writes a key only when the caller named it", async () => {
    const fetchMock = ok({});
    vi.stubGlobal("fetch", fetchMock);
    await httpApi.patchAssuranceSettings({ priority: "integrity" });
    const [, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(JSON.parse(init.body as string)).toEqual({ priority: "integrity" });

    await httpApi.patchAssuranceSettings({ scrubMaxReadRate: 1024, scrubReadBudgetPerDay: null });
    const [, second] = fetchMock.mock.calls[1] as [string, RequestInit];
    expect(JSON.parse(second.body as string)).toEqual({ scrub_max_read_rate: 1024, scrub_read_budget_per_day: null });
  });

  it("reads the reads document", async () => {
    const fetchMock = ok({
      day: "2026-12-24", bytes_by_op: { reconcile: 5, scrub: 7 }, budget_bytes_per_day: 100, budget_remaining_bytes: 93,
      last_full_coverage_at: "2026-12-20T00:00:00Z", poll_interval_seconds: 5940, protected_bytes: 1000,
      sets: [{ backup_set_id: "a/b", coverage_age_seconds: 86400, cadence_seconds: 604800, protected_bytes: 400, priority: "integrity" }],
      drive: { kind: "hdd", rated_workload_tb_per_year: 180 }
    });
    vi.stubGlobal("fetch", fetchMock);
    const r = await httpApi.getAssuranceReads();
    expect(String(fetchMock.mock.calls[0][0])).toMatch(/\/assurance\/reads$/);
    expect(r.bytesByOp).toEqual({ reconcile: 5, scrub: 7 });
    expect(r.budget).toEqual({ bytesPerDay: 100, remainingBytes: 93 });
    expect(r.sets[0]).toMatchObject({ backupSetId: "a/b", coverageAgeSeconds: 86400, priority: "integrity" });
    expect(r.drive).toEqual({ kind: "hdd", ratedWorkloadTbPerYear: 180 });
  });
});
