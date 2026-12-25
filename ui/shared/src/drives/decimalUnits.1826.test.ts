import { describe, expect, it } from "vitest";
import { decimalBytes } from "@shared/utilities/format";
import { retndTotalsLine } from "./driveText";
import { coverageWarning } from "@shared/assurance/readPlan";

describe("sizes beside a drive rating use decimal units (#1826)", () => {
  it("a terabyte is 10^12 bytes and a gigabyte 10^9", () => {
    expect(decimalBytes(1e12)).toBe("1.0 TB");
    expect(decimalBytes(147e9)).toBe("147.0 GB");
    expect(decimalBytes(2_500_000)).toBe("2.5 MB");
    expect(decimalBytes(0)).toBe("0 B");
    expect(decimalBytes(512)).toBe("512 B");
  });

  it("retnd's own totals on a drive are decimal, so they add up against the lifetime TB", () => {
    const line = retndTotalsLine({
      readBytes: 48.2e12,
      writtenBytes: 31.4e12,
      retndReadBytes: 200e9,
      retndWrittenBytes: 500e9,
      retndCountedSince: "2026-12-01T00:00:00Z"
    });
    expect(line).toContain("read 200.0 GB");
    expect(line).toContain("wrote 500.0 GB");
  });

  it("the budget warning names the budget in decimal units too", () => {
    const warning = coverageWarning({
      scrubCadenceSeconds: 7 * 86_400,
      pollIntervalSeconds: 3600,
      localBytes: 1e12,
      budget: { bytesPerDay: 10e9, remainingBytes: 10e9 },
      modes: [{ priority: "drive_life", bytesPerDay: 10e9, bytesPerDayIsUpperBound: false, mostBytesPerDay: 10e9, longestUndetectedSeconds: 100 * 86_400, longestUndetectedIsLowerBound: false, metadataChangeFoundWithinSeconds: 3600 }]
    } as never);
    expect(warning).toContain("10.0 GB a day");
    expect(warning).toContain("reading 1.0 TB");
  });
});
