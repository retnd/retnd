import { describe, expect, it } from "vitest";
import { basisSentence, formatTerabytes, formatYearsLeft, retndShare, workloadSentence } from "./driveText";

describe("years left are shown as an average and a spread (#1826)", () => {
  it("writes 6.2 ± 1.1 years", () => {
    expect(formatYearsLeft({ mean: 6.2, sd: 1.1, basis: "weekly_writes" })).toBe("6.2 ± 1.1 years");
  });

  it("leaves the spread out when there is none, and does not invent one", () => {
    const text = formatYearsLeft({ mean: 3.4, sd: null, basis: "lifetime_average" });
    expect(text).toBe("3.4 years");
    expect(text).not.toContain("±");
  });

  it("says one year in the singular", () => {
    expect(formatYearsLeft({ mean: 1, sd: null, basis: "weekly_writes" })).toBe("1.0 year");
  });

  it("rounds to one decimal", () => {
    expect(formatYearsLeft({ mean: 6.24999, sd: 1.05, basis: "weekly_writes" })).toBe("6.2 ± 1.1 years");
  });
});

describe("the basis of the estimate is said in plain words (#1826)", () => {
  it("explains the weekly writes basis", () => {
    expect(basisSentence("weekly_writes")).toMatch(/weekly writes/i);
    expect(basisSentence("weekly_writes")).toMatch(/rated endurance/i);
  });

  it("says why a young drive has no spread", () => {
    expect(basisSentence("lifetime_average")).toMatch(/fewer than four full weeks/i);
    expect(basisSentence("lifetime_average")).toMatch(/lifetime average/i);
  });

  it("says when the wear percentage stands in for a missing rating", () => {
    expect(basisSentence("wear_percent")).toMatch(/wear percentage/i);
  });

  it("passes a basis it does not know through instead of hiding it", () => {
    expect(basisSentence("something_new")).toContain("something_new");
  });
});

describe("hard disks get a workload, never years (#1826)", () => {
  it("compares the yearly workload with the maker's rating", () => {
    const text = workloadSentence({ tbPerYear: 38.4, ratedTbPerYear: 180 });
    expect(text).toContain("38.4 TB");
    expect(text).toContain("180 TB");
    expect(text).toMatch(/reads and writes/i);
    expect(text).not.toMatch(/years/i);
  });

  it("says the rating is missing when it is", () => {
    expect(workloadSentence({ tbPerYear: 38.4, ratedTbPerYear: null })).toMatch(/no rating/i);
  });
});

describe("numbers", () => {
  it("shows terabytes, and a missing value as missing", () => {
    expect(formatTerabytes(48.2e12)).toBe("48.2 TB");
    expect(formatTerabytes(null)).toBe("missing");
    expect(formatTerabytes(0)).toBe("0 TB");
  });

  it("gives retnd's share of the drive's traffic", () => {
    expect(retndShare(1_000_000, 4_000_000)).toBe("25%");
    expect(retndShare(null, 4_000_000)).toBe("missing");
    expect(retndShare(10, 0)).toBe("missing");
  });
});
