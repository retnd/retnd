import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";
import { open, preselectTheme, setTheme } from "./helpers";

const STRANDED = "xk-2026-06-14-a";
const beat = (ms: number, p: Page) => (process.env.E2E_VIDEO ? p.waitForTimeout(ms) : Promise.resolve());

test.use({ viewport: { width: 1280, height: 900 }, video: process.env.E2E_VIDEO ? { mode: "on", size: { width: 1280, height: 900 } } : "off" });

for (const theme of ["light", "dark"] as const) {
  test("#1765 walkthrough (" + theme + "): Escape on the Supersede dialog, then Tab, then Cancel on Rotate key", async ({ page }) => {
    test.setTimeout(120_000);
    await preselectTheme(page, theme);
    await open(page, "/settings", "encryption-external-rotation");
    await setTheme(page, theme);
    const card = page.locator("[data-encryption-card]");
    const opener = card.locator('tr[data-key-id="' + STRANDED + '"]').getByRole("button", { name: "Supersede" });
    await expect(opener).toBeVisible();
    await opener.scrollIntoViewIfNeeded();
    await page.mouse.move(1270, 5);
    await beat(900, page);
    await opener.focus();
    await beat(900, page);
    await page.keyboard.press("Enter");
    const dlg = page.getByRole("dialog", { name: "Supersede " + STRANDED + "?" });
    await expect(dlg).toBeVisible();
    await beat(1200, page);
    await page.keyboard.press("Escape");
    await expect(dlg).toBeHidden();
    await expect(opener).toBeFocused();
    await beat(1500, page);
    await page.keyboard.press("Tab");
    await expect(card.locator(":focus")).toHaveCount(1);
    await expect(opener).not.toBeFocused();
    await beat(1500, page);
  });

  test("#1765 walkthrough (" + theme + "): Cancel on Rotate key puts focus back and the tooltip stays shut", async ({ page }) => {
    test.setTimeout(120_000);
    await preselectTheme(page, theme);
    await open(page, "/settings", "encryption-on");
    await setTheme(page, theme);
    const card = page.locator("[data-encryption-card]");
    const opener = card.getByRole("button", { name: "Rotate key" });
    await expect(opener).toBeVisible();
    await opener.scrollIntoViewIfNeeded();
    await page.mouse.move(1270, 5);
    await beat(900, page);
    await opener.focus();
    await page.keyboard.press("Enter");
    const dlg = page.getByRole("dialog", { name: "Rotate the managed key?" });
    await expect(dlg).toBeVisible();
    await beat(1400, page);
    await page.keyboard.press("Enter");
    await expect(dlg).toBeHidden();
    await expect(opener).toBeFocused();
    await expect(page.locator(".tooltip__pop:visible")).toHaveCount(0);
    await beat(2000, page);
  });
}
