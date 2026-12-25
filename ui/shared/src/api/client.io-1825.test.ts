import { afterEach, describe, expect, it, vi } from "vitest";
import { httpApi } from "./client";

const ok = (body: unknown) => vi.fn().mockResolvedValue({ ok: true, status: 200, headers: new Headers(), json: async () => body });

afterEach(() => { vi.unstubAllGlobals(); });

describe("#1825 the client's wire for priority, read rate and budget", () => {
  it("reads them off the settings document, and leaves them absent unless written", async () => {
    vi.stubGlobal("fetch", ok({
      configured: true, priority: "integrity",
      scrub: { cadence_seconds: 604800, strategy: "auto", max_read_rate_bytes_per_second: 41943040, max_read_rate_written: true, read_budget_per_day_bytes: 0, read_budget_per_day_written: true }
    }));
    const s = await httpApi.getAssuranceSettings();
    expect(s.priority).toBe("integrity");
    expect(s.scrub.maxReadRate).toBe(41943040);
    expect(s.scrub.readBudgetPerDay).toBe(0);

    vi.stubGlobal("fetch", ok({ configured: false, scrub: { cadence_seconds: 604800, strategy: "auto", max_read_rate_bytes_per_second: 41943040, max_read_rate_written: false } }));
    const old = await httpApi.getAssuranceSettings();
    expect(old.priority).toBeUndefined();
    expect(old.scrub.maxReadRate).toBeUndefined();
    expect(old.scrub.readBudgetPerDay).toBeUndefined();
  });

  it("writes a key only when the caller named it, and -1 clears", async () => {
    const fetchMock = ok({});
    vi.stubGlobal("fetch", fetchMock);
    await httpApi.patchAssuranceSettings({ priority: "integrity" });
    const [, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(JSON.parse(init.body as string)).toEqual({ priority: "integrity" });

    await httpApi.patchAssuranceSettings({ scrubMaxReadRate: 1024, scrubReadBudgetPerDay: null });
    const [, second] = fetchMock.mock.calls[1] as [string, RequestInit];
    expect(JSON.parse(second.body as string)).toEqual({ scrub_max_read_rate_bytes_per_second: 1024, scrub_read_budget_per_day_bytes: -1 });
  });

  it("keeps a spent budget as 0 left and no budget as nothing", async () => {
    const body = (remaining: number | null, perDay: number) => ({ generated_at: "2026-12-24T00:00:00Z", bytes_today: [], read_budget_per_day_bytes: perDay, read_budget_remaining_bytes: remaining, sets: [], modes: [] });
    vi.stubGlobal("fetch", ok(body(0, 100)));
    expect((await httpApi.getAssuranceReads()).budget).toEqual({ bytesPerDay: 100, remainingBytes: 0 });
    vi.stubGlobal("fetch", ok(body(null, 0)));
    expect((await httpApi.getAssuranceReads()).budget).toEqual({ bytesPerDay: null, remainingBytes: null });
  });

  it("reads the reads document, the server's figures as they are", async () => {
    const fetchMock = ok({
      generated_at: "2026-12-24T00:00:00Z", bytes_today: [{ op: "reconcile", bytes: 5 }, { op: "scrub", bytes: 7 }],
      read_budget_per_day_bytes: 100, read_budget_remaining_bytes: 93, read_rate_limit_bytes_per_second: 0,
      last_full_coverage_at: "2026-12-20T00:00:00Z", poll_interval_seconds: 5940, scrub_cadence_seconds: 604800, local_bytes: 1000,
      sets: [{ backup_set_id: "a/b", priority: "integrity", local_bytes: 400, coverage_age_seconds: 86400 }],
      modes: [{ priority: "integrity", bytes_per_day: 9, bytes_per_day_is_upper_bound: true, most_bytes_per_day: 0, longest_undetected_seconds: 5940, longest_undetected_is_lower_bound: true, metadata_change_found_within_seconds: 5940 }]
    });
    vi.stubGlobal("fetch", fetchMock);
    const r = await httpApi.getAssuranceReads();
    expect(String(fetchMock.mock.calls[0][0])).toMatch(/\/assurance\/reads$/);
    expect(r.bytesToday).toEqual([{ op: "reconcile", bytes: 5 }, { op: "scrub", bytes: 7 }]);
    expect(r.budget).toEqual({ bytesPerDay: 100, remainingBytes: 93 });
    expect(r.readRateLimit).toBeNull();
    expect(r.since).toBeNull();
    expect(r.sets[0]).toMatchObject({ backupSetId: "a/b", coverageAgeSeconds: 86400, priority: "integrity", localBytes: 400 });
    expect(r.modes[0]).toMatchObject({ priority: "integrity", bytesPerDayIsUpperBound: true, longestUndetectedIsLowerBound: true });
  });
});
