import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";
import { measureContrast, open, setTheme } from "./helpers";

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

async function radioAccentRatio(page: Page) {
  return page.evaluate(() => {
    const radio = document.querySelector('[data-testid="retention-selection"] input[type="radio"]:checked') as HTMLElement;
    const canvas = document.createElement("canvas").getContext("2d")!;
    const rgb = (value: string) => {
      canvas.clearRect(0, 0, 1, 1);
      canvas.fillStyle = "#000";
      canvas.fillStyle = value;
      canvas.fillRect(0, 0, 1, 1);
      return [...canvas.getImageData(0, 0, 1, 1).data].slice(0, 3);
    };
    const channel = (v: number) => {
      const s = v / 255;
      return s <= 0.03928 ? s / 12.92 : Math.pow((s + 0.055) / 1.055, 2.4);
    };
    const luminance = (c: number[]) => 0.2126 * channel(c[0]) + 0.7152 * channel(c[1]) + 0.0722 * channel(c[2]);
    let card: number[] = [255, 255, 255];
    for (let n: Element | null = radio.parentElement; n; n = n.parentElement) {
      const bg = getComputedStyle(n).backgroundColor;
      if (bg && bg !== "rgba(0, 0, 0, 0)" && bg !== "transparent") {
        card = rgb(bg);
        break;
      }
    }
    const accent = rgb(getComputedStyle(radio).accentColor);
    const [hi, lo] = [luminance(accent), luminance(card)].sort((a, b) => b - a);
    return { ratio: Math.round(((hi + 0.05) / (lo + 0.05)) * 100) / 100, accent: accent.join(","), card: card.join(",") };
  });
}

for (const theme of ["light", "dark"] as const) {
  test(`#1699 the checked radio's accent stands out from its card (${theme})`, async ({ page }) => {
    await openSettings(page, "retention-additional");
    await setTheme(page, theme);
    const { ratio, accent, card } = await radioAccentRatio(page);
    console.log("CONTRAST 1699 radio accent " + theme + " | " + ratio.toFixed(2) + ":1 (needs 3) | rgb(" + accent + ") on rgb(" + card + ")");
    expect(ratio).toBeGreaterThanOrEqual(3);
  });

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
