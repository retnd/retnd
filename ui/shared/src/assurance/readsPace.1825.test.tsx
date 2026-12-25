import { afterEach, describe, expect, it } from "vitest";
import { cleanup, render, screen } from "@testing-library/react";
import { ApiProvider } from "@shared/api/ApiContext";
import { createMockApi } from "@shared/api/mock";
import { AssuranceReadsCard } from "./AssuranceReadsCard";
import { yearlyRatingLine } from "./readPlan";

afterEach(cleanup);

describe("the yearly pace is the pace of the hours counted, not of the whole day (#1825, N6)", () => {
  it("scales what was read in 2 hours to a whole day before the year", () => {
    const line = yearlyRatingLine({ kind: "hdd", ratedWorkloadTbPerYear: 180 }, 36.5e9, 2);
    expect(line).toMatch(/pace of the last 2 hours/);
    expect(line).toMatch(/88\.[0-9]%|89%|88%/);
  });

  it("does not claim more than an hour of pace from less than an hour", () => {
    expect(yearlyRatingLine({ kind: "hdd", ratedWorkloadTbPerYear: 180 }, 1.5e9, 0.1)).toMatch(/pace of the last hour/);
  });

  it("names the hard disk with the lowest rating, because the reads are of every set", () => {
    expect(yearlyRatingLine({ kind: "hdd", ratedWorkloadTbPerYear: 180 }, 36.5e9, 24)).toMatch(/lowest rated hard disk/);
  });
});

describe("the budget line names its window (#1825, N3)", () => {
  it("says left in the last 24 hours, not left today", async () => {
    render(
      <ApiProvider api={createMockApi("default")}>
        <AssuranceReadsCard />
      </ApiProvider>
    );
    const budget = await screen.findByTestId("reads-budget");
    expect(budget).toHaveTextContent(/left in the last 24 hours/);
    expect(budget).not.toHaveTextContent(/left today/);
  });
});
