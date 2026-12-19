import { expect, test } from "@playwright/test";
import type { Locator, Page } from "@playwright/test";
import { open, preselectTheme, setTheme, spaGo } from "./helpers";

const beat = async (p: Page, ms = 1100) => {
  await p.mouse.move(1270, 5);
  await p.waitForTimeout(ms);
};
const into = (loc: Locator) => loc.evaluate((el) => el.scrollIntoView({ block: "center" }));

test.use({ viewport: { width: 1280, height: 900 }, video: process.env.E2E_VIDEO ? { mode: "on", size: { width: 1280, height: 900 } } : "off" });

for (const theme of ["light", "dark"] as const) {
  test("1516 set keep-previous walkthrough (" + theme + "): replace a set's own key reference and keep the old one", async ({ page }) => {
    test.setTimeout(240_000);
    await preselectTheme(page, theme);
    await open(page, "/sets/production/auth-config", "encryption-external-set");
    const card = page.locator("[data-set-encryption]");
    await expect(card).toBeVisible();
    await setTheme(page, theme);
    await page.getByRole("button", { name: "Hide terminal" }).click();
    await into(card);
    await beat(page, 2200);

    await card.getByRole("button", { name: "Use a different key reference for this set" }).click();
    await card.getByRole("textbox", { name: "Path to the key file" }).fill("/etc/retnd/keys/set-2026.txt");
    await expect(card.getByRole("checkbox", { name: "Keep the current reference for reading copies already written" })).toBeChecked();
    const echo = card.getByText("retnd encryption backup-set production/auth-config --mode required --external-file /etc/retnd/keys/set-2026.txt --keep-previous", { exact: true });
    await expect(echo).toBeVisible();
    await echo.evaluate((el) => {
      let line: HTMLElement | null = el;
      while (line && getComputedStyle(line).overflowX !== "auto") line = line.parentElement;
      if (line) line.scrollLeft = line.scrollWidth;
    });
    await into(card.locator(".ekeep"));
    await beat(page, 3600);

    await card.getByRole("button", { name: "Save reference for this set" }).click();
    await expect(card.getByText("Key: file: /etc/retnd/keys/set-2026.txt")).toBeVisible();
    await into(card);
    await beat(page, 2400);

    await spaGo(page, "/settings");
    const kept = page.locator("[data-encryption-card] [data-kept-reference]");
    await expect(kept).toHaveCount(1);
    await into(page.locator("[data-kept-references]"));
    await beat(page, 3200);
  });
}
