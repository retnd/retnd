import { describe, expect, it } from "vitest";
import { costOfModes, coverageWarning, parseByteSize, yearlyShare } from "./readPlan";

const GB = 1e9;
const protectedBytes = 686 * GB;
const week = 7 * 86_400;
const base = { protectedBytes, cadenceSeconds: week, pollIntervalSeconds: 5940 };

describe("#1825 what each priority reads in a day", () => {
  it("drive life reads the sets' size over the cadence, times 1.5, when no budget is written", () => {
    const { drive_life } = costOfModes(base);
    expect(drive_life.bytesPerDay).toBeCloseTo((protectedBytes / 7) * 1.5, -3);
    expect(drive_life.unnoticedSeconds).toBe(week);
  });

  it("drive life with a written budget reads that budget, and takes longer than the cadence when it is too small", () => {
    const { drive_life } = costOfModes({ ...base, budgetBytesPerDay: 50 * GB });
    expect(drive_life.bytesPerDay).toBe(50 * GB);
    expect(drive_life.unnoticedSeconds).toBeCloseTo((protectedBytes / (50 * GB)) * 86_400, 0);
  });

  it("a budget of 0 is no budget, so drive life averages the size over the cadence", () => {
    const { drive_life } = costOfModes({ ...base, budgetBytesPerDay: 0 });
    expect(drive_life.bytesPerDay).toBeCloseTo(protectedBytes / 7, -3);
  });

  it("integrity reads every copy once per poll, with no budget, and finds a flipped bit within one cycle", () => {
    const { integrity } = costOfModes({ ...base, budgetBytesPerDay: 50 * GB });
    expect(integrity.bytesPerDay).toBeCloseTo((protectedBytes * 86_400) / 5940, -6);
    expect(integrity.unnoticedSeconds).toBe(5940);
  });

  it("a read rate limit caps what either mode can read in a day and stretches the cycle", () => {
    const rate = 40 * 1e6;
    const { integrity, drive_life } = costOfModes({ ...base, maxReadRate: rate });
    expect(integrity.bytesPerDay).toBe(rate * 86_400);
    expect(integrity.unnoticedSeconds).toBeCloseTo(protectedBytes / rate, 0);
    expect(drive_life.bytesPerDay).toBeLessThanOrEqual(rate * 86_400);
  });
});

describe("#1825 share of the drive's yearly workload", () => {
  it("is bytes a year over the rated terabytes", () => {
    expect(yearlyShare(1e12, 365)).toBeCloseTo(1, 6);
    expect(yearlyShare(147 * GB, 180)).toBeCloseTo((147 * GB * 365) / 180e12, 6);
  });

  it("is unknown without a rating", () => {
    expect(yearlyShare(1e12, undefined)).toBeNull();
    expect(yearlyShare(1e12, 0)).toBeNull();
  });
});

describe("#1825 the warning when the budget cannot cover the cadence", () => {
  it("fires when the budget over the cadence is under the protected size", () => {
    expect(coverageWarning({ ...base, budgetBytesPerDay: 50 * GB })).toMatch(/7d/);
  });

  it("is silent for the default budget and for no budget", () => {
    expect(coverageWarning(base)).toBeNull();
    expect(coverageWarning({ ...base, budgetBytesPerDay: 0 })).toBeNull();
  });

  it("fires when a read rate limit cannot move the protected size within the cadence", () => {
    expect(coverageWarning({ ...base, maxReadRate: 100_000 })).not.toBeNull();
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
