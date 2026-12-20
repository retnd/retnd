import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";
import { chooseLocalDirectory, engineChoice, rail } from "./1703-wizard-steps";
import { contrastReport, open, preselectTheme, setTheme } from "./helpers";

async function toRetention(page: Page) {
  await open(page, "/sets/new");
  await chooseLocalDirectory(page, "photos", "/srv/photos");
  await rail(page, "Engine").click();
  await engineChoice(page, "kopia").check();
  await rail(page, "Repository").click();
  await page.getByRole("radio", { name: /primary-nas/ }).check();
  await rail(page, "Retention").click();
}

async function measure(page: Page, label: string, selector: string) {
  const all = await contrastReport(page, selector);
  expect(all.length, label + " has text to measure").toBeGreaterThan(0);
  const worst = all.reduce((a, b) => (b.ratio < a.ratio ? b : a));
  console.log("CONTRAST " + label + " | " + worst.ratio.toFixed(2) + ":1 (needs " + worst.need + ") | " + JSON.stringify(worst.text));
  expect(all.filter((m) => m.ratio < m.need).map((m) => m.text + " " + m.ratio.toFixed(2)), label).toEqual([]);
}

for (const theme of ["light", "dark"] as const) {
  test("#1707 W2.1 contrast, " + theme + ": the new wizard sentences and the operation rule meet WCAG AA", async ({ page }) => {
    await preselectTheme(page, theme);
    await toRetention(page);
    await setTheme(page, theme);
    await measure(page, "retention note " + theme, '[data-testid="retention-source-untouched"]');
    await rail(page, "Review").click();
    await measure(page, "review delete-from-source tile " + theme, '[data-testid="review-source-delete"]');
    await page.getByRole("button", { name: /^Save & enable$/ }).hover();
    await expect(page.locator(".tooltip__pop:visible")).toContainText(/first run/i);
    await measure(page, "save and enable tooltip " + theme, ".tooltip__pop:not([hidden])");
    await open(page, "/sets/production/postgres-primary/restore", "default");
    await setTheme(page, theme);
    await page.getByRole("button", { name: "Continue" }).click();
    await page.getByRole("button", { name: "Continue" }).click();
    await page.getByLabel("Restore into").fill("/srv/restored");
    await page.getByRole("button", { name: "Continue" }).click();
    await page.getByRole("button", { name: "Start restore" }).click();
    await expect(page.getByTestId("operation-deletion-rule")).toBeVisible();
    await measure(page, "operation deletion rule " + theme, '[data-testid="operation-deletion-rule"]');
  });
}
