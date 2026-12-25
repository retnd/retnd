import { expect, test } from "@playwright/test";
import { open } from "./helpers";

const SETTINGS = "/settings#assurance";

test.describe("#1825 what was read, on the Assurance page", () => {
  test("bytes read today by operation, the budget and the coverage age", async ({ page }) => {
    await open(page, SETTINGS);
    const reads = page.getByTestId("assurance-reads");
    await expect(reads.getByTestId("reads-by-op").getByTestId("reads-op-reconcile")).toBeVisible();
    await expect(reads.getByTestId("reads-op-scrub")).toContainText(/GB/);
    await expect(reads.getByTestId("reads-budget")).toContainText(/left/);
    await expect(reads.getByTestId("reads-coverage-production/postgres-primary")).toContainText(/\d+d/);
  });

  test("a budget that cannot cover the cadence is a warning, not a footnote", async ({ page }) => {
    await open(page, SETTINGS, "io-budget-short");
    await expect(page.getByTestId("reads-budget-warning")).toContainText(/cannot cover/i);
    await expect(page.getByTestId("reads-budget-warning")).toBeVisible();
  });

  test("no budget says so", async ({ page }) => {
    await open(page, SETTINGS, "io-no-budget");
    await expect(page.getByTestId("reads-budget")).toContainText(/no daily budget/i);
  });
});
