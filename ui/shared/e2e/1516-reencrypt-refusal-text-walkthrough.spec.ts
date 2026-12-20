import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";
import { open, preselectTheme, setTheme } from "./helpers";

const DRAINING = "mk-2026-09-03-a";

const beat = async (p: Page, ms = 1100) => {
  await p.mouse.move(1270, 5);
  await p.waitForTimeout(ms);
};

test.use({ viewport: { width: 1280, height: 900 }, video: process.env.E2E_VIDEO ? { mode: "on", size: { width: 1280, height: 900 } } : "off" });

for (const theme of ["light", "dark"] as const) {
  test("1516 reencrypt-refusal-text walkthrough (" + theme + "): a tier refusal read in the dialog", async ({ page }) => {
    test.setTimeout(120_000);
    await preselectTheme(page, theme);
    await open(page, "/settings", "encryption-external-tier-held");
    const card = page.locator("[data-encryption-card]");
    const row = card.locator('tr[data-key-id="' + DRAINING + '"]');
    await expect(row).toBeVisible();
    await setTheme(page, theme);
    await row.evaluate((el) => el.scrollIntoView({ block: "center" }));
    await beat(page, 1600);
    await row.getByRole("button", { name: "Re-encrypt…" }).click();
    const dlg = page.getByRole("dialog", { name: "Re-encrypt the copies under " + DRAINING });
    await expect(dlg.locator("[data-reencrypt-plan]")).toBeVisible();
    await beat(page, 3200);
    const table = dlg.locator(".table-scroll").first();
    for (const to of [0.5, 1]) {
      await table.evaluate((el, f) => el.scrollTo({ top: (el.scrollHeight - el.clientHeight) * f, behavior: "instant" }), to);
      await beat(page, 2600);
    }
  });
}
