import { describe, expect, it } from "vitest";
import { yearlyRatingLine } from "./readPlan";

describe("how much of a hard disk's yearly rating the reads use (#1826)", () => {
  it("gives a hard disk its share of the yearly rating", () => {
    expect(yearlyRatingLine({ kind: "hdd", ratedWorkloadTbPerYear: 180 }, 36.5e9)).toMatch(/7\.4%|7%/);
    expect(yearlyRatingLine({ kind: "hdd", ratedWorkloadTbPerYear: 180 }, 36.5e9)).toMatch(/180 TB a year/);
  });

  it("says missing when the hard disk has no rating", () => {
    expect(yearlyRatingLine({ kind: "hdd" }, 1e9)).toMatch(/missing/);
  });

  it("draws nothing for an SSD, which wears from writes", () => {
    expect(yearlyRatingLine({ kind: "ssd" }, 1e12)).toBeNull();
    expect(yearlyRatingLine(undefined, 1e12)).toBeNull();
  });

  it("says why for a volume it cannot map", () => {
    expect(yearlyRatingLine({ kind: "unknown", reason: "the volume is a network share" }, 1e9)).toBe("the volume is a network share");
  });
});