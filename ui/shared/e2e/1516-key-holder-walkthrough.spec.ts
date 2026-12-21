import { expect, test } from "@playwright/test";
import type { Locator, Page } from "@playwright/test";
import { open, preselectTheme, setTheme } from "./helpers";

const beat = async (p: Page, ms = 1100) => {
  await p.mouse.move(1270, 5);
  await p.waitForTimeout(ms);
};
const into = (loc: Locator) => loc.evaluate((el) => el.scrollIntoView({ block: "center" }));

test.use({ viewport: { width: 1280, height: 900 }, video: process.env.E2E_VIDEO ? { mode: "on", size: { width: 1280, height: 900 } } : "off" });

for (const theme of ["light", "dark"] as const) {
  test("1516 key holder walkthrough (" + theme + "): the header follows the provider in force", async ({ page }) => {
    test.setTimeout(240_000);
    await preselectTheme(page, theme);
    await open(page, "/settings", "encryption-confirmed");
    const card = page.locator("[data-encryption-card]");
    const chip = card.locator(".card__header [data-echip]");
    await expect(chip).toContainText("Managed key active");
    await setTheme(page, theme);
    await into(card.locator(".card__header"));
    await beat(page, 2000);
    await chip.hover();
    await expect(page.locator(".tooltip__pop:visible")).toContainText("This deployment created the key");
    await page.waitForTimeout(2600);
    await beat(page, 800);

    await card.getByRole("button", { name: "Use an external key reference instead" }).click();
    const dlg = page.getByRole("dialog", { name: "Use an external key reference" });
    await dlg.getByRole("textbox", { name: "Path to the key file" }).pressSequentially("/etc/retnd/keys/age-2027.txt", { delay: 40 });
    await beat(page, 1600);
    await dlg.getByRole("button", { name: "Save reference" }).click();
    await expect(dlg).toBeHidden();
    await expect(chip).toContainText("External key file active");
    await into(card.locator(".card__header"));
    await beat(page, 2400);
    await chip.hover();
    await expect(page.locator(".tooltip__pop:visible")).toContainText("New copies are written under the key the file you named yields");
    await page.waitForTimeout(2600);
    await beat(page, 600);

    await open(page, "/settings", "encryption-external-managed-active");
    await expect(chip).toContainText("External key file active");
    await setTheme(page, theme);
    await into(card.locator(".card__header"));
    await beat(page, 2200);
    await chip.hover();
    await expect(page.locator(".tooltip__pop:visible")).toContainText("New copies are written under the key the file you named yields");
    await page.waitForTimeout(3000);
    await beat(page, 600);
    await into(card.locator('tr[data-key-id="mk-2026-12-10-a"]'));
    await expect(card.locator('tr[data-key-id="mk-2026-12-10-a"] [data-key-state]')).toHaveText("Active");
    await beat(page, 2600);
  });
}
