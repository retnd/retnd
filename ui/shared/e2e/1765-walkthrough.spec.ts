import { expect, test } from "@playwright/test";
import { open } from "./helpers";

const STRANDED = "xk-2026-06-14-a";
const beat = (ms: number, p: import("@playwright/test").Page) => (process.env.E2E_VIDEO ? p.waitForTimeout(ms) : Promise.resolve());

test("#1765 walkthrough: Escape on the Supersede dialog, then Tab", async ({ page }) => {
  await open(page, "/settings", "encryption-external-rotation");
  const card = page.locator("[data-encryption-card]");
  const opener = card.locator('tr[data-key-id="' + STRANDED + '"]').getByRole("button", { name: "Supersede" });
  await expect(opener).toBeVisible();
  await opener.scrollIntoViewIfNeeded();
  await beat(900, page);
  await opener.focus();
  await beat(900, page);
  await page.keyboard.press("Enter");
  const dlg = page.getByRole("dialog", { name: "Supersede " + STRANDED + "?" });
  await expect(dlg).toBeVisible();
  await beat(1200, page);
  await page.keyboard.press("Escape");
  await expect(dlg).toBeHidden();
  await beat(1500, page);
  await page.keyboard.press("Tab");
  await beat(1500, page);
  await expect(card.locator(":focus")).toHaveCount(1);
});
