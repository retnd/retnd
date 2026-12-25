import { describe, expect, it } from "vitest";
import type { AssuranceReads } from "@shared/api/contracts";
import { coverageWarning, formatByteSize, parseByteSize, yearlyShare } from "./readPlan";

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
  it.each([["40MB", 40e6], ["1GB", 1e9], ["500 KB", 500e3], ["0", 0], ["1.5GB", 1.5e9], ["2TB", 2e12], ["40MiB", 40 * 1024 ** 2], ["1GiB", 1024 ** 3], ["500 KiB", 500 * 1024], ["2TiB", 2 * 1024 ** 4]])("%s", (text, n) => {
    expect(parseByteSize(text)).toBe(n);
  });

  it.each([["100GB"], ["40MB"], ["2TB"], ["500KB"], ["40MiB"], ["3GiB"], ["0"]])("%s is shown back as typed", (text) => {
    expect(formatByteSize(parseByteSize(text)!)).toBe(text);
  });

  it("shows a size that is only exact in binary with the binary unit, and anything else as bytes", () => {
    expect(formatByteSize(40 * 1024 ** 2)).toBe("40MiB");
    expect(formatByteSize(1234567)).toBe("1234567");
  });

  it.each(["", "MB", "-4MB", "forty", "12 parsecs"])("refuses %j", (text) => {
    expect(parseByteSize(text)).toBeNull();
  });
});
