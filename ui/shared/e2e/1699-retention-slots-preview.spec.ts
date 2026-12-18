import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";
import { measureContrast, open, setTheme } from "./helpers";

/**
 * Issue #1699, the slots view. Under selection: additional the retention
 * preview and the snapshot retention page show each tier's slots (number,
 * bucket, backup, date, a verified mark, and empty rows) and each DELETE
 * says which backup took its slot. Under overlapping both read as before.
 */
const SET = "/sets/production/postgres-primary";
const slots = (page: Page) => page.getByTestId("retention-slots");
const tierSlots = (page: Page, tier: string) => slots(page).locator(`[data-testid="retention-slots-tier"][data-tier="${tier}"]`);

async function openPreview(page: Page, scenario: string) {
  await open(page, SET, scenario);
  await page.getByRole("button", { name: "Preview retention plan" }).click();
  await expect(page.getByRole("dialog", { name: "Retention preview" })).toBeVisible();
}

test.describe("#1699 the retention preview dialog", () => {
  test("shows every tier's slots with number, bucket, backup, date and a verified mark", async ({ page }) => {
    await openPreview(page, "retention-additional");

    await expect(tierSlots(page, "DAILY").getByTestId("retention-slot")).toHaveCount(7);
    const first = tierSlots(page, "DAILY").getByTestId("retention-slot").first();
    await expect(first).toContainText("backup-20260828.dump.zst");
    await expect(first).toContainText("2026-08-28");
    await expect(first.getByTestId("slot-verified")).toHaveText("Verified");

    await expect(tierSlots(page, "WEEKLY").getByTestId("retention-slot")).toHaveCount(5);
    await expect(tierSlots(page, "WEEKLY").getByTestId("retention-slot").first()).toContainText("2026-W34");
    await expect(tierSlots(page, "MONTHLY").getByTestId("retention-slot")).toHaveCount(12);
    await expect(tierSlots(page, "MONTHLY").getByTestId("retention-slot").first()).toContainText("2026-07");
  });

  test("draws the slots a set does not have yet as empty, with nothing verified in them", async ({ page }) => {
    await openPreview(page, "retention-additional");

    const empties = slots(page).locator('[data-testid="retention-slot"][data-filled="false"]');
    await expect(empties).toHaveCount(3 + 3 + 10);
    await expect(empties.first().getByTestId("slot-empty")).toHaveText("Empty");
    await expect(empties.first().getByTestId("slot-verified")).toHaveCount(0);
  });

  test("a DELETE names the backup that took its slot", async ({ page }) => {
    await openPreview(page, "retention-additional");

    const displaced = page.getByTestId("displaced-by");
    await expect(displaced).toHaveCount(2);
    await expect(displaced.first()).toContainText("backup-20260828.dump.zst");
  });

  test("under overlapping the dialog has no slots and no displaced-by", async ({ page }) => {
    await openPreview(page, "default");

    await expect(page.getByText("backup-20260806.dump.zst")).toBeVisible();
    await expect(slots(page)).toHaveCount(0);
    await expect(page.getByTestId("displaced-by")).toHaveCount(0);
  });
});

test.describe("#1699 the snapshot retention page", () => {
  test("shows the slots above the verdicts, empty ones included, and who took a deleted snapshot's slot", async ({ page }) => {
    await open(page, SET + "/snapshot-retention", "retention-additional");

    await expect(slots(page)).toBeVisible();
    await expect(tierSlots(page, "DAILY").getByTestId("retention-slot").first()).toContainText("k7f3a91c22e8b40d");
    await expect(tierSlots(page, "DAILY").getByTestId("retention-slot").first().getByTestId("slot-verified")).toBeVisible();
    await expect(slots(page).locator('[data-testid="retention-slot"][data-filled="false"]').first()).toBeVisible();
    await expect(page.getByTestId("displaced-by").first()).toBeVisible();
  });

  test("under overlapping the page has no slots card", async ({ page }) => {
    await open(page, SET + "/snapshot-retention", "default");

    await expect(page.getByRole("heading", { name: "What the next pass would do" })).toBeVisible();
    await expect(slots(page)).toHaveCount(0);
    await expect(page.getByTestId("displaced-by")).toHaveCount(0);
  });
});

for (const theme of ["light", "dark"] as const) {
  test(`#1699 the dialog's slots, the verified mark, the empty rows and the displaced-by line are legible (${theme})`, async ({ page }) => {
    await openPreview(page, "retention-additional");
    await setTheme(page, theme);
    await expect(slots(page)).toBeVisible();
    expect(await measureContrast(page, "1699 dialog slots " + theme, '[data-testid="retention-slots"]')).toEqual([]);
    expect(await measureContrast(page, "1699 dialog delete list " + theme, '[role="dialog"]')).toEqual([]);
  });

  test(`#1699 the snapshot page's slots are legible (${theme})`, async ({ page }) => {
    await open(page, SET + "/snapshot-retention", "retention-additional");
    await expect(slots(page)).toBeVisible();
    await setTheme(page, theme);
    expect(await measureContrast(page, "1699 snapshot slots " + theme, '[data-testid="retention-slots"]')).toEqual([]);
  });
}
