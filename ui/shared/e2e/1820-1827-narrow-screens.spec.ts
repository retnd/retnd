import { expect, test } from "@playwright/test";
import { open } from "./helpers";

test.describe("#1820 #1827 narrow screens", () => {
  test.use({ viewport: { width: 360, height: 800 } });

  test("Settings does not scroll sideways, the validators table scrolls inside its frame (#1820)", async ({ page }) => {
    await open(page, "/settings");
    const frame = page.locator("#validators .table-scroll");
    await expect(frame).toBeVisible();
    expect(await frame.evaluate((e) => e.scrollWidth > e.clientWidth)).toBe(true);
    const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
    expect(overflow, "sideways scroll in px").toBeLessThanOrEqual(0);
  });

  test("the cost table keeps its label column narrow, so a price column shows beside it (#1827)", async ({ page }) => {
    await open(page, "/storage-costs");
    const table = page.getByTestId("cost-table-all");
    await expect(table).toBeVisible();
    const label = await table.getByRole("rowheader", { name: "Copies" }).boundingBox();
    const frame = await table.locator("xpath=ancestor::*[contains(@class,'table-scroll')][1]").boundingBox();
    expect(label!.width, "label column px").toBeLessThanOrEqual(frame!.width / 2);
    const first = await table.getByRole("cell").first().boundingBox();
    expect(first!.x, "first price column starts inside the frame").toBeLessThan(frame!.x + frame!.width - 100);
  });
});

test.describe("#1827 the cost table labels at 1280px", () => {
  test("a row label wraps inside its 150px column instead of running under the prices (#1827)", async ({ page }) => {
    await page.setViewportSize({ width: 1280, height: 900 });
    await open(page, "/storage-costs");
    const table = page.getByTestId("cost-table-all");
    await expect(table).toBeVisible();
    const cut = await table.locator("tbody th").evaluateAll((els) => els.filter((e) => e.scrollWidth > e.clientWidth).map((e) => e.textContent));
    expect(cut, "labels wider than their cell").toEqual([]);
  });
});
