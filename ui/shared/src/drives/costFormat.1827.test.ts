import { describe, expect, it } from "vitest";
import { cellText, formatMoney, minimumStorageText } from "./costFormat";

describe("a price that is not known is missing, never zero (#1827)", () => {
  it("shows null as missing", () => {
    expect(formatMoney(null, "USD")).toBe("missing");
    expect(cellText({ value: null, atLeast: null, reason: "no price for this region" }, "USD")).toBe("missing");
  });

  it("shows a real zero as zero", () => {
    expect(formatMoney(0, "USD")).toBe("0.00 USD");
    expect(cellText({ value: 0, atLeast: null, reason: null }, "USD")).toBe("0.00 USD");
  });

  it("keeps the significant digits of a tiny price", () => {
    expect(formatMoney(0.00017, "USD")).toBe("0.00017 USD");
    expect(formatMoney(21.5149, "USD")).toBe("21.51 USD");
  });

  it("does not round a small price to nothing", () => {
    expect(formatMoney(0.0000043, "USD")).not.toBe("0.00 USD");
  });
});

describe("minimum storage time", () => {
  it("says none, a number of days, or missing", () => {
    expect(minimumStorageText(0)).toBe("none");
    expect(minimumStorageText(30)).toBe("30 days");
    expect(minimumStorageText(1)).toBe("1 day");
    expect(minimumStorageText(null)).toBe("missing");
  });
});