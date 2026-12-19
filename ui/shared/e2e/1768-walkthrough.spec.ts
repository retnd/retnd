import { expect, test } from "@playwright/test";
import type { Locator, Page } from "@playwright/test";
import { open, preselectTheme, setTheme } from "./helpers";

const OLD = "xk-2026-06-14-a";

const beat = async (p: Page, ms = 1100) => {
  await p.mouse.move(1270, 5);
  await p.waitForTimeout(ms);
};
const into = (loc: Locator) => loc.evaluate((el) => el.scrollIntoView({ block: "center" }));

test.use({ viewport: { width: 1280, height: 900 }, video: process.env.E2E_VIDEO ? { mode: "on", size: { width: 1280, height: 900 } } : "off" });

for (const theme of ["light", "dark"] as const) {
  test("1768 walkthrough (" + theme + "): the row says what is true for its key, and the refusal agrees", async ({ page }) => {
    test.setTimeout(240_000);
    await preselectTheme(page, theme);
    await open(page, "/settings", "encryption-external-writer");
    const table = page.locator("[data-encryption-card]").getByRole("table", { name: "Keys" });
    await expect(table.locator("tr[data-key-id]").first()).toBeVisible();
    await setTheme(page, theme);
    const row = table.locator('tr[data-key-id="' + OLD + '"]');
    await into(row);
    await expect(row.locator("[data-supersede-prompt]")).toHaveText("last yielded by a reference kept for reading");
    await beat(page, 3200);
    await row.getByRole("button", { name: "Supersede" }).click();
    const dlg = page.getByRole("dialog", { name: "Supersede " + OLD + "?" });
    await beat(page, 2000);
    await dlg.getByRole("button", { name: "Supersede", exact: true }).click();
    await expect(dlg.getByRole("alert")).toContainText("still yields key " + OLD);
    await beat(page, 3200);
    await dlg.getByRole("button", { name: "Not now" }).click();
    await expect(row.locator("[data-key-state]")).toHaveText("Active");
    await beat(page, 1800);
    await open(page, "/settings", "encryption-external-newer");
    const table2 = page.locator("[data-encryption-card]").getByRole("table", { name: "Keys" });
    await expect(table2.locator("tr[data-key-id]").first()).toBeVisible();
    const row2 = table2.locator('tr[data-key-id="' + OLD + '"]');
    await into(row2);
    await expect(row2.locator("[data-supersede-prompt]")).toHaveText("a newer active external key exists");
    await beat(page, 3200);
  });
}
