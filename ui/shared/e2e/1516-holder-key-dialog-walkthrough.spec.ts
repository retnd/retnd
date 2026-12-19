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
  test("1516 holder key dialog walkthrough (" + theme + "): the replace dialog counts the key in force, and an unresolved reference reads not checked yet", async ({ page }) => {
    test.setTimeout(240_000);
    await preselectTheme(page, theme);
    await open(page, "/settings", "encryption-external-set");
    const card = page.locator("[data-encryption-card]");
    const header = card.locator(".card__header");
    const chip = header.locator("[data-echip]");
    await expect(card.locator('tr[data-key-id="xk-2026-12-01-a"]')).toBeVisible();
    await setTheme(page, theme);
    await into(header);
    await beat(page, 1600);

    await card.getByRole("button", { name: "Use an external key reference instead" }).click();
    const dlg = page.getByRole("dialog", { name: "Use an external key reference" });
    await expect(dlg.locator(".ekeep__why")).toContainText("The 31 copies under the old key");
    await into(dlg.locator(".ekeep__why"));
    await beat(page, 3000);
    await dlg.getByRole("button", { name: "Cancel" }).click();
    await expect(dlg).toBeHidden();

    await open(page, "/settings", "encryption-external-replace");
    await setTheme(page, theme);
    await expect(chip).toHaveAttribute("data-state", "key-external-file");
    await into(header);
    await beat(page, 1600);
    await card.getByRole("button", { name: "Use an external key reference instead" }).click();
    await dlg.getByRole("checkbox", { name: "Keep the current reference for reading copies already written" }).uncheck();
    await dlg.getByLabel("Environment variable").check();
    await dlg.getByLabel("Variable name").pressSequentially("EMPTY", { delay: 60 });
    await beat(page, 1200);
    await dlg.getByRole("button", { name: "Save reference" }).click();
    await expect(dlg).toBeHidden();
    await expect(chip).toHaveAttribute("data-state", "key-external-unchecked");
    await into(header);
    await beat(page, 3200);
  });
}
