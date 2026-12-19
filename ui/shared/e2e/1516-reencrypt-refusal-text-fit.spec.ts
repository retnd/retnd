import { expect, test } from "@playwright/test";
import type { Locator, Page } from "@playwright/test";
import { open, preselectTheme, setTheme } from "./helpers";

const DRAINING = "mk-2026-09-03-a";

const SHORT_VIEWPORTS = [
  { width: 1280, height: 720 },
  { width: 1280, height: 768 },
  { width: 360, height: 740 }
];

async function fitsTheViewport(page: Page, dlg: Locator) {
  const box = (await dlg.boundingBox())!;
  const viewport = page.viewportSize()!;
  expect(box.y, "the top of the dialog is cut off").toBeGreaterThanOrEqual(0);
  expect(box.y + box.height, "the bottom of the dialog, with its buttons, is below the screen").toBeLessThanOrEqual(viewport.height);
  const buttons = dlg.locator(".card__footer button");
  await expect(buttons).toHaveCount(2);
  for (let i = 0; i < 2; i++) {
    const button = (await buttons.nth(i).boundingBox())!;
    expect(button.y + button.height, "a button is below the screen").toBeLessThanOrEqual(viewport.height);
  }
}

async function keyDialog(page: Page): Promise<Locator> {
  await preselectTheme(page, "light");
  await open(page, "/settings", "encryption-external-tier-held");
  const row = page.locator("[data-encryption-card]").locator('tr[data-key-id="' + DRAINING + '"]');
  await expect(row).toBeVisible();
  await setTheme(page, "light");
  await row.getByRole("button", { name: "Re-encrypt…" }).click();
  const dlg = page.getByRole("dialog", { name: "Re-encrypt the copies under " + DRAINING });
  await expect(dlg.locator("[data-reencrypt-plan]")).toBeVisible();
  return dlg;
}

async function suiteDialog(page: Page, scenario: string): Promise<Locator> {
  await preselectTheme(page, "light");
  await open(page, "/", scenario);
  await setTheme(page, "light");
  await page.locator('[data-suite-health="age/v1"]').getByRole("button", { name: "Re-encrypt under current suite" }).click();
  const dlg = page.getByRole("dialog", { name: "Re-encrypt under current suite" });
  await expect(dlg.locator("[data-reencrypt-plan]")).toBeVisible();
  return dlg;
}

test.describe("#1516 a tier refusal drawn whole leaves the dialog's buttons on the screen", () => {
  for (const viewport of SHORT_VIEWPORTS) {
    test("the key's dialog fits a " + viewport.width + " by " + viewport.height + " window", async ({ page }) => {
      await page.setViewportSize(viewport);
      const dlg = await keyDialog(page);
      await expect(dlg).toContainText("refused by a retention tier");
      await fitsTheViewport(page, dlg);
    });

    test("the suite's dialog fits a " + viewport.width + " by " + viewport.height + " window and its last verdict can be read", async ({ page }) => {
      await page.setViewportSize(viewport);
      const dlg = await suiteDialog(page, "encryption-suite-tier-held");
      await expect(dlg).toContainText("refused by a retention tier");
      const verdicts = dlg.getByRole("table", { name: "Dry run by key" }).locator("li");
      await expect(verdicts).toHaveCount(12);
      await fitsTheViewport(page, dlg);
      const last = verdicts.last();
      await last.scrollIntoViewIfNeeded();
      await expect(last).toContainText("then run this again");
      await expect(last).toBeInViewport();
    });
  }
});

test.describe("#1516 only a tier's refusal is drawn whole", () => {
  test("a refusal that is not a tier's is still cut at 80 characters with its Copy button", async ({ page }) => {
    const dlg = await suiteDialog(page, "encryption-suite-lifecycle");
    await dlg.getByRole("radiogroup", { name: "Destination" }).getByRole("radio", { name: "usb_shelf" }).check();
    const refused = dlg.locator("[data-clipped]").filter({ hasText: "same medium only" });
    await expect(refused).toHaveCount(1);
    await expect(refused.getByRole("button", { name: "Copy" })).toBeVisible();
    await expect(refused).toContainText("…");
    await expect(dlg).not.toContainText("a copy is never rewritten in place");
  });
});
