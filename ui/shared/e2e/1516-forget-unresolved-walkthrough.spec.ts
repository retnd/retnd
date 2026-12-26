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
  test("1516 forget-unresolved walkthrough (" + theme + "): keep, Supersede at once, Forget off until the reference resolves", async ({ page }) => {
    test.setTimeout(120_000);
    await preselectTheme(page, theme);
    await open(page, "/settings", "encryption-external-replace");
    const card = page.locator("[data-encryption-card]");
    await expect(card.locator("tr[data-key-id]").first()).toBeVisible();
    await setTheme(page, theme);
    await into(card.getByRole("button", { name: "Use an external key reference instead" }));
    await beat(page, 1600);
    await card.getByRole("button", { name: "Use an external key reference instead" }).click();
    const dlg = page.getByRole("dialog", { name: "Use an external key reference" });
    await dlg.getByRole("textbox", { name: "Path to the key file" }).fill("/etc/retnd/keys/age-2026.txt");
    await expect(dlg.getByRole("checkbox", { name: "Keep the current reference for reading copies already written" })).toBeChecked();
    await beat(page, 2000);
    await dlg.getByRole("button", { name: "Save reference" }).click();
    const sup = page.getByRole("dialog", { name: "Supersede xk-2026-06-14-a?" });
    await expect(sup).toBeVisible();
    await beat(page, 2400);
    await sup.getByRole("button", { name: "Not now" }).click();
    await into(card.locator("[data-kept-references]"));
    await beat(page, 2000);

    await open(page, "/settings", "encryption-external-rotation");
    await expect(card.locator("[data-kept-reference]")).toHaveCount(2);
    await setTheme(page, theme);
    await into(card.locator("[data-kept-references]"));
    await expect(card.locator("[data-kept-reference]").nth(1).locator("[data-forget-note]")).toHaveText("This reference has not resolved, so what it opens cannot be counted: Forget asks you to confirm.");
    await beat(page, 3200);
  });
}
