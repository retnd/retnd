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
  test("1516 holder key walkthrough (" + theme + "): the header names the key the reference in force yields", async ({ page }) => {
    test.setTimeout(240_000);
    await preselectTheme(page, theme);
    await open(page, "/settings", "encryption-external-replace");
    const card = page.locator("[data-encryption-card]");
    const header = card.locator(".card__header");
    const chip = header.locator("[data-echip]");
    const facts = card.locator("dl").first();
    await expect(chip).toContainText("External key file active");
    await setTheme(page, theme);
    await into(header);
    await beat(page, 2200);

    await card.getByRole("button", { name: "Use an external key reference instead" }).click();
    const dlg = page.getByRole("dialog", { name: "Use an external key reference" });
    await dlg.getByRole("checkbox", { name: "Keep the current reference for reading copies already written" }).uncheck();
    await dlg.getByRole("textbox", { name: "Path to the key file" }).pressSequentially("/etc/retnd/keys/age-2027.txt", { delay: 40 });
    await beat(page, 1400);
    await dlg.getByRole("button", { name: "Save reference" }).click();
    await expect(dlg).toBeHidden();
    await expect(facts).toContainText("file /etc/retnd/keys/age-2027.txt");
    await expect(facts).toContainText("no copy written under it yet");
    await into(header);
    await beat(page, 3200);

    await open(page, "/settings", "encryption-external-set");
    await expect(card.locator('tr[data-key-id="xk-2026-12-01-a"]')).toBeVisible();
    await setTheme(page, theme);
    await expect(facts).toContainText("xk-2026-11-02-a");
    await into(header);
    await beat(page, 2600);
    await into(card.locator('tr[data-key-id="xk-2026-12-01-a"]'));
    await beat(page, 2200);

    await open(page, "/settings", "encryption-external-unchecked");
    await setTheme(page, theme);
    await expect(facts).toContainText("(not resolved yet)");
    await into(header);
    await beat(page, 3200);
  });
}
