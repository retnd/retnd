import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";
import { chooseLocalDirectory, engineChoice, rail } from "./1703-wizard-steps";
import { open, preselectTheme, setTheme } from "./helpers";

const beat = async (p: Page, ms = 1400) => {
  await p.mouse.move(1270, 5);
  await p.waitForTimeout(ms);
};

test.use({ viewport: { width: 1280, height: 900 }, video: process.env.E2E_VIDEO ? { mode: "on", size: { width: 1280, height: 900 } } : "off" });

for (const theme of ["light", "dark"] as const) {
  test("1707 W2.1 walkthrough wizard (" + theme + "): an incremental set's wizard says nothing is deleted, and Save & enable says what it does", async ({ page }) => {
    test.skip(!process.env.E2E_VIDEO, "recording only, run with E2E_VIDEO=1");
    test.setTimeout(240_000);
    await preselectTheme(page, theme);
    await open(page, "/sets/new");
    await setTheme(page, theme);
    await chooseLocalDirectory(page, "photos", "/srv/photos");
    await rail(page, "Engine").click();
    await engineChoice(page, "kopia").check();
    await rail(page, "Repository").click();
    await page.getByRole("radio", { name: /primary-nas/ }).check();
    await rail(page, "Retention").click();
    await expect(page.getByText("Inherited chain")).toBeVisible();
    await beat(page, 2000);
    await page.getByTestId("retention-source-untouched").evaluate((el) => el.scrollIntoView({ block: "center" }));
    await beat(page, 2600);
    await rail(page, "Review").click();
    await expect(page.getByTestId("review-source-delete")).toContainText("never");
    await page.getByTestId("review-source-delete").evaluate((el) => el.scrollIntoView({ block: "center" }));
    await beat(page, 3000);
    await page.getByRole("button", { name: /^Save & enable$/ }).hover();
    await expect(page.locator(".tooltip__pop:visible")).toContainText(/first run/i);
    await page.waitForTimeout(3200);
    await page.getByRole("button", { name: /^Save & enable$/ }).click();
    await expect(page).toHaveURL(/\/sets$/);
    const card = page.locator("article.card").filter({ hasText: "photos" });
    await expect(card).toContainText("no restore point has been taken for this backup set yet");
    await card.evaluate((el) => el.scrollIntoView({ block: "start" }));
    await page.evaluate(() => window.scrollBy(0, -100));
    await beat(page, 3200);
  });

  test("1707 W2.1 walkthrough restore (" + theme + "): the restore says nothing is deleted from the source", async ({ page }) => {
    test.skip(!process.env.E2E_VIDEO, "recording only, run with E2E_VIDEO=1");
    test.setTimeout(240_000);
    await preselectTheme(page, theme);
    await open(page, "/sets/production/postgres-primary/restore", "default");
    await setTheme(page, theme);
    await beat(page, 1200);
    await page.getByRole("button", { name: "Continue" }).click();
    await page.getByRole("button", { name: "Continue" }).click();
    await page.getByLabel("Restore into").fill("/srv/restored");
    await page.getByRole("button", { name: "Continue" }).click();
    await beat(page, 1500);
    await page.getByRole("button", { name: "Start restore" }).click();
    await expect(page.getByTestId("operation-deletion-rule")).toContainText("Nothing is deleted from the source");
    await beat(page, 3600);
  });
}
