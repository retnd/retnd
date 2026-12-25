import { describe, expect, it } from "vitest";
import type { AssuranceReads } from "@shared/api/contracts";
import { coverageWarning, parseByteSize, yearlyShare } from "./readPlan";

const reads = (over: Partial<AssuranceReads> = {}, lifeUndetected = 7 * 86_400 + 5940): AssuranceReads => ({
  generatedAt: "2026-12-24T00:00:00Z", since: null, bytesToday: [], budget: { bytesPerDay: 100e9, remainingBytes: 50e9 }, readRateLimit: null,
  pollIntervalSeconds: 5940, scrubCadenceSeconds: 7 * 86_400, localBytes: 686e9, lastFullCoverageAt: null, sets: [],
  modes: [{ priority: "drive_life", bytesPerDay: 100e9, bytesPerDayIsUpperBound: false, mostBytesPerDay: 100e9, longestUndetectedSeconds: lifeUndetected, longestUndetectedIsLowerBound: false, metadataChangeFoundWithinSeconds: 5940 }],
  ...over
});

describe("#1825 share of the drive's yearly workload", () => {
  it("is bytes a year over the rated terabytes", () => {
    expect(yearlyShare(1e12, 365)).toBeCloseTo(1, 6);
    expect(yearlyShare(147e9, 180)).toBeCloseTo((147e9 * 365) / 180e12, 6);
  });

  it("is unknown without a rating", () => {
    expect(yearlyShare(1e12, undefined)).toBeNull();
    expect(yearlyShare(1e12, 0)).toBeNull();
  });
});

describe("#1825 the warning when the budget cannot cover the cadence", () => {
  it("fires when the server says reading everything takes longer than the cadence plus a poll", () => {
    expect(coverageWarning(reads({}, 14 * 86_400))).toMatch(/7d/);
  });

  it("is silent when the server says it fits", () => {
    expect(coverageWarning(reads())).toBeNull();
  });

  it("is silent with no budget", () => {
    expect(coverageWarning(reads({ budget: { bytesPerDay: null, remainingBytes: null } }, 90 * 86_400))).toBeNull();
  });
});

describe("#1825 byte sizes the way the configuration spells them", () => {
  it.each([["40MB", 40 * 1024 ** 2], ["1GB", 1024 ** 3], ["500 KB", 500 * 1024], ["0", 0], ["1.5GB", 1.5 * 1024 ** 3], ["2TB", 2 * 1024 ** 4]])("%s", (text, n) => {
    expect(parseByteSize(text)).toBe(n);
  });

  it.each(["", "MB", "-4MB", "forty", "12 parsecs"])("refuses %j", (text) => {
    expect(parseByteSize(text)).toBeNull();
  });
});
