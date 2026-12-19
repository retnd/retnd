import { expect, test } from "@playwright/test";
import type { Locator, Page } from "@playwright/test";
import { open, preselectTheme, setTheme } from "./helpers";

const DRAINING = "mk-2026-09-03-a";

const beat = async (p: Page, ms = 1100) => {
  await p.mouse.move(1270, 5);
  await p.waitForTimeout(ms);
};
const into = (loc: Locator) => loc.evaluate((el) => el.scrollIntoView({ block: "center" }));

test.use({ viewport: { width: 1280, height: 900 }, video: process.env.E2E_VIDEO ? { mode: "on", size: { width: 1280, height: 900 } } : "off" });

for (const theme of ["light", "dark"] as const) {
  test("1517 walkthrough (" + theme + "): re-encrypt by key is offered the medium the engine proposes", async ({ page }) => {
    test.setTimeout(120_000);
    await preselectTheme(page, theme);
    await open(page, "/settings", "encryption-external-rotation");
    const card = page.locator("[data-encryption-card]");
    const row = card.locator('tr[data-key-id="' + DRAINING + '"]');
    await expect(row).toBeVisible();
    await setTheme(page, theme);
    await into(row);
    await beat(page, 1600);
    await row.getByRole("button", { name: "Re-encrypt…" }).click();
    const dlg = page.getByRole("dialog", { name: "Re-encrypt the copies under " + DRAINING });
    await expect(dlg.getByRole("radiogroup", { name: "Destination" }).getByRole("radio", { name: "usb_shelf" })).toBeVisible();
    await expect(dlg.getByText("the engine proposed no destination")).toHaveCount(0);
    await beat(page, 2600);
    await dlg.getByRole("radio", { name: "usb_shelf" }).click();
    await expect(dlg.getByRole("button", { name: "Re-encrypt 9 copies" })).toBeEnabled();
    await beat(page, 2600);
    await dlg.getByRole("button", { name: "Re-encrypt 9 copies" }).click();
    await expect(dlg.getByRole("status")).toContainText("Started: operation");
    await beat(page, 2200);
  });
}
