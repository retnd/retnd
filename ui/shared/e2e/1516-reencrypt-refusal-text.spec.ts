import { expect, test } from "@playwright/test";
import type { Locator, Page } from "@playwright/test";
import { measureContrast, open, preselectTheme, setTheme } from "./helpers";

const DRAINING = "mk-2026-09-03-a";
const TIER_HELD = "encryption-external-tier-held";
const TAKES_IT = "usb_shelf";

const refusalFor = (artifact: string) =>
  "placement: a retention tier still selects the copy on its medium: a retention tier still selects the copy of " + artifact +
  ' on "offsite_s3" (the daily tier selects it (both) and its medium is "offsite_s3"), so a run would write and verify the new copy ' +
  "and then be refused the old copy's delete, and key " + DRAINING + " would count no ACTIVE copy while that tier still reads under it; " +
  'point that tier at "' + TAKES_IT + '" first (retnd settings patch --tier-medium NAME=' + TAKES_IT +
  ", or retnd backup-set retention for a set with its own chain), then run this again";

const squash = (s: string) => s.replace(/\s+/g, " ").trim();

async function opened(page: Page, theme: "light" | "dark" = "light"): Promise<Locator> {
  await preselectTheme(page, theme);
  await open(page, "/settings", TIER_HELD);
  const card = page.locator("[data-encryption-card]");
  const row = card.locator('tr[data-key-id="' + DRAINING + '"]');
  await expect(row).toBeVisible();
  await setTheme(page, theme);
  await row.getByRole("button", { name: "Re-encrypt…" }).click();
  const dlg = page.getByRole("dialog", { name: "Re-encrypt the copies under " + DRAINING });
  await expect(dlg.locator("[data-reencrypt-plan]")).toBeVisible();
  return dlg;
}

test.describe("#1516 a re-encrypt refused by a retention tier says so and tells the operator what to run", () => {
  test("the lead line names the tier as the reason, not a missing destination", async ({ page }) => {
    const dlg = await opened(page);
    await expect(dlg).toContainText("refused by a retention tier");
    await expect(dlg.getByText("the engine proposed no destination")).toHaveCount(0);
    await expect(dlg.getByRole("radio")).toHaveCount(0);
    await expect(dlg.getByRole("button", { name: "Choose a destination" })).toBeDisabled();
  });

  test("every verdict is the engine's whole sentence, ending at the command that fixes it", async ({ page }) => {
    const dlg = await opened(page);
    const rows = dlg.getByRole("table", { name: "Copies under this key" }).locator("tbody tr");
    await expect(rows).toHaveCount(9);
    for (let i = 0; i < 9; i++) {
      const artifact = "production/postgres-primary/postgres-prod-202608" + String(10 + i) + ".dump.zst";
      const verdict = rows.nth(i).locator("td").nth(2);
      await expect(verdict).toHaveText("refused: " + refusalFor(artifact));
    }
    await expect(dlg.getByText("retnd settings patch --tier-medium NAME=" + TAKES_IT, { exact: false }).first()).toBeVisible();
    expect(squash(await dlg.innerText())).not.toContain("a retention ti…");
  });

  test("the verdict wraps inside the dialog: nothing is cut off at the cell edge and the last row can be reached", async ({ page }) => {
    const dlg = await opened(page);
    const rows = dlg.getByRole("table", { name: "Copies under this key" }).locator("tbody tr");
    const box = (await dlg.boundingBox())!;
    for (const i of [0, 8]) {
      const cell = rows.nth(i).locator("td").nth(2);
      await cell.scrollIntoViewIfNeeded();
      await expect(cell).toContainText("then run this again");
      const m = await cell.evaluate((el) => ({
        scrollW: el.scrollWidth, clientW: el.clientWidth, fontSize: parseFloat(getComputedStyle(el).fontSize), height: el.getBoundingClientRect().height,
        left: el.getBoundingClientRect().left, right: el.getBoundingClientRect().right, nowrap: getComputedStyle(el).whiteSpace
      }));
      expect(m.scrollW).toBeLessThanOrEqual(m.clientW + 1);
      expect(m.nowrap).not.toBe("nowrap");
      expect(m.height).toBeGreaterThan(m.fontSize * 2);
      expect(m.left).toBeGreaterThanOrEqual(box.x);
      expect(m.right).toBeLessThanOrEqual(box.x + box.width + 1);
    }
    const last = rows.nth(8).locator("td").nth(2);
    await expect(last).toBeInViewport();
    const dlgScroll = await dlg.evaluate((el) => el.scrollWidth <= el.clientWidth + 1);
    expect(dlgScroll).toBe(true);
  });

  test("the echo and the clipped ids stay as they were", async ({ page }) => {
    const dlg = await opened(page);
    await expect(dlg.getByText("retnd encryption reencrypt --key " + DRAINING + " --dry-run", { exact: true })).toBeVisible();
    await expect(dlg.getByText("Dry run: 9 copies under " + DRAINING, { exact: false })).toBeVisible();
  });

  for (const theme of ["light", "dark"] as const) {
    test("contrast of the dialog meets AA in the " + theme + " theme", async ({ page }) => {
      const dlg = await opened(page, theme);
      await expect(dlg).toContainText("refused by a retention tier");
      expect(await measureContrast(page, "1516 reencrypt refusal " + theme, "[role=dialog]")).toEqual([]);
    });
  }
});
