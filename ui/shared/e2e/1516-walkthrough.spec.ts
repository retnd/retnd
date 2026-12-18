import { expect, test } from "@playwright/test";
import type { Locator, Page } from "@playwright/test";
import { open, preselectTheme, setTheme } from "./helpers";

const OLD = "xk-2026-06-14-a";
const DRAINING = "mk-2026-09-03-a";

const beat = async (p: Page, ms = 1100) => {
  await p.mouse.move(1270, 5);
  await p.waitForTimeout(ms);
};
const into = (loc: Locator) => loc.evaluate((el) => el.scrollIntoView({ block: "center" }));

test.use({ viewport: { width: 1280, height: 900 }, video: process.env.E2E_VIDEO ? { mode: "on", size: { width: 1280, height: 900 } } : "off" });

for (const theme of ["light", "dark"] as const) {
  test("1516 walkthrough (" + theme + "): the keys card, supersede, retire with the count, re-encrypt by key", async ({ page }) => {
    test.setTimeout(240_000);
    await preselectTheme(page, theme);
    await open(page, "/settings", "encryption-external-rotation");
    const card = page.locator("[data-encryption-card]");
    const table = card.getByRole("table", { name: "Keys" });
    await expect(table.locator("tr[data-key-id]").first()).toBeVisible();
    await setTheme(page, theme);
    await into(table);
    await beat(page, 2800);

    await into(card.locator("[data-kept-references]"));
    await expect(card.locator("[data-kept-reference]")).toHaveCount(2);
    await beat(page, 2400);

    await into(table);
    await table.locator('tr[data-key-id="' + OLD + '"]').getByRole("button", { name: "Supersede" }).click();
    const sup = page.getByRole("dialog", { name: "Supersede " + OLD + "?" });
    await expect(sup).toContainText("This cannot be undone.");
    await beat(page, 2600);
    await sup.getByRole("button", { name: "Supersede", exact: true }).click();
    await expect(table.locator('tr[data-key-id="' + OLD + '"] [data-key-state]')).toHaveText("Superseded");
    await beat(page, 2400);

    await table.locator('tr[data-key-id="' + DRAINING + '"]').getByRole("button", { name: "Retire" }).click();
    const retire = page.getByRole("dialog", { name: "Retire " + DRAINING + "?" });
    await expect(retire.locator("[data-retire-count]")).toContainText("9 active copies still record " + DRAINING);
    await beat(page, 3000);
    await retire.getByRole("button", { name: "Re-encrypt these copies…" }).click();
    const reencrypt = page.getByRole("dialog", { name: "Re-encrypt the copies under " + DRAINING });
    await expect(reencrypt.getByRole("button", { name: "Choose a destination" })).toBeDisabled();
    await beat(page, 2200);
    await reencrypt.getByRole("radio", { name: "offsite_cold" }).click();
    await expect(reencrypt.locator("[data-reencrypt-bytes]")).toContainText("a run that resumes after an interruption");
    await expect(reencrypt.getByRole("button", { name: "Re-encrypt 9 copies" })).toBeEnabled();
    await beat(page, 3600);
  });
}
