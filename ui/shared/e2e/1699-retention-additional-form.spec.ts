import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";
import { measureContrast, open, setTheme } from "./helpers";

/**
 * Issue #1699, the web form for selection: additional.
 *
 * A control above the tier list says how the tiers count backups. Under
 * additional the Window unit is gone, Keep is a number of backups, and one
 * line adds the tiers up. "Restore default chain" on an additional policy
 * stays additional and never sends a window unit, which the service refuses
 * with a selection the operator could not see.
 */
const OWN = "Each tier keeps its own backups";
const OLDER = "Tiers share backups (older behaviour)";
const SET = "/sets/production/postgres-primary";

const retentionCard = (page: Page) => page.locator("section.card").filter({ has: page.getByRole("heading", { name: "Retention policy" }) });
const tier = (page: Page, n: number) => page.getByRole("group", { name: "Tier " + n });
const summary = (page: Page) => page.getByTestId("retention-selection-summary");

async function openSettings(page: Page, scenario: string) {
  await open(page, "/settings", scenario);
  await expect(page.getByRole("group", { name: "Tier 1" }).first()).toBeVisible();
}

test.describe("#1699 the Settings retention form, additional deployment", () => {
  test("the selection sits above the tier list, additional chosen, with the sum under it", async ({ page }) => {
    await openSettings(page, "retention-additional");
    const card = retentionCard(page);

    await expect(card.getByRole("radio", { name: OWN })).toBeChecked();
    await expect(card.getByRole("radio", { name: OLDER })).not.toBeChecked();
    await expect(summary(page)).toHaveText("Up to 24 restore points: 7 daily + 5 weekly + 12 monthly");

    const control = await card.getByTestId("retention-selection").boundingBox();
    const firstTier = await tier(page, 1).boundingBox();
    expect(control && firstTier && control.y + control.height <= firstTier.y).toBe(true);
  });

  test("Window unit is gone from every tier and Keep counts backups", async ({ page }) => {
    await openSettings(page, "retention-additional");

    for (const n of [1, 2, 3]) await expect(tier(page, n).getByLabel("Window unit")).toHaveCount(0);
    await expect(tier(page, 1).getByLabel("Keep")).toHaveAccessibleDescription(/number of backups/i);
  });

  test("the summary follows an edit, and the older behaviour brings Window unit back", async ({ page }) => {
    await openSettings(page, "retention-additional");

    await tier(page, 1).getByLabel("Keep").fill("9");
    await expect(summary(page)).toHaveText("Up to 26 restore points: 9 daily + 5 weekly + 12 monthly");

    await retentionCard(page).getByRole("radio", { name: OLDER }).check();
    await expect(summary(page)).toHaveCount(0);
    await expect(tier(page, 2).getByLabel("Window unit")).toBeVisible();
    await retentionCard(page).getByRole("radio", { name: OWN }).check();
    await expect(tier(page, 2).getByLabel("Window unit")).toHaveCount(0);
  });

  test("an edit saves, and Restore default chain saves too, and it is additional all the way", async ({ page }) => {
    await openSettings(page, "retention-additional");
    const card = retentionCard(page);

    await tier(page, 1).getByLabel("Keep").fill("9");
    await card.getByRole("button", { name: "Save retention policy" }).click();
    await expect(card.getByText(/Retention policy saved/)).toBeVisible();
    await expect(card.getByText(/window_unit/)).toHaveCount(0);

    await card.getByRole("button", { name: "Restore default chain" }).click();
    await expect(tier(page, 1).getByLabel("Keep")).toHaveValue("7");
    await expect(tier(page, 2).getByLabel("Window unit")).toHaveCount(0);
    await card.getByRole("button", { name: "Save retention policy" }).click();
    await expect(card.getByText(/Retention policy saved/)).toBeVisible();
    await expect(card.getByText(/window_unit/)).toHaveCount(0);
    await expect(card.getByRole("radio", { name: OWN })).toBeChecked();
    await expect(summary(page)).toHaveText("Up to 24 restore points: 7 daily + 5 weekly + 12 monthly");
  });
});

test.describe("#1699 the Settings retention form, overlapping deployment", () => {
  test("reads as it did: older behaviour chosen, Window unit shown, no sum", async ({ page }) => {
    await openSettings(page, "default");
    const card = retentionCard(page);

    await expect(card.getByRole("radio", { name: OLDER })).toBeChecked();
    await expect(summary(page)).toHaveCount(0);
    await expect(tier(page, 2).getByLabel("Window unit")).toHaveValue("month");
  });

  test("choosing additional hides the window units and saves a chain the service accepts", async ({ page }) => {
    await openSettings(page, "default");
    const card = retentionCard(page);

    await card.getByRole("radio", { name: OWN }).check();
    await expect(tier(page, 2).getByLabel("Window unit")).toHaveCount(0);
    await expect(summary(page)).toHaveText("Up to 22 restore points: 7 daily + 3 weekly + 12 monthly");
    await card.getByRole("button", { name: "Save retention policy" }).click();
    await expect(card.getByText(/Retention policy saved/)).toBeVisible();
    await expect(card.getByRole("radio", { name: OWN })).toBeChecked();
  });
});

test.describe("#1699 a backup set's own policy", () => {
  test("starts on the deployment's additional selection and saves it", async ({ page }) => {
    await open(page, SET, "retention-additional");
    await page.getByRole("button", { name: "Give this set its own policy" }).click();

    await expect(page.getByRole("radio", { name: OWN })).toBeChecked();
    await expect(tier(page, 2).getByLabel("Window unit")).toHaveCount(0);
    await tier(page, 1).getByLabel("Keep").fill("10");
    await expect(summary(page)).toHaveText("Up to 27 restore points: 10 daily + 5 weekly + 12 monthly");
    await page.getByRole("button", { name: "Save this set's policy" }).click();
    await expect(page.getByRole("button", { name: "Edit this set's policy" })).toBeVisible();

    await page.getByRole("button", { name: "Edit this set's policy" }).click();
    await expect(page.getByRole("radio", { name: OWN })).toBeChecked();
  });

  test("on an overlapping deployment the editor says older behaviour and still shows Window unit", async ({ page }) => {
    await open(page, SET, "default");
    await page.getByRole("button", { name: "Give this set its own policy" }).click();

    await expect(page.getByRole("radio", { name: OLDER })).toBeChecked();
    await expect(tier(page, 2).getByLabel("Window unit")).toHaveValue("month");
  });
});

for (const theme of ["light", "dark"] as const) {
  test(`#1699 the selection control and the summary line are legible (${theme})`, async ({ page }) => {
    await openSettings(page, "retention-additional");
    await setTheme(page, theme);
    await expect(summary(page)).toBeVisible();
    expect(await measureContrast(page, "1699 selection " + theme, '[data-testid="retention-selection"]')).toEqual([]);
  });

  test(`#1699 the older-behaviour state of the control is legible (${theme})`, async ({ page }) => {
    await openSettings(page, "default");
    await setTheme(page, theme);
    await expect(page.getByTestId("retention-selection")).toBeVisible();
    expect(await measureContrast(page, "1699 selection older " + theme, '[data-testid="retention-selection"]')).toEqual([]);
  });
}
