import { expect, test } from "@playwright/test";
import { measureContrast, open, setTheme } from "./helpers";

test.describe("#1827 the cost comparison", () => {
  test("a table for everything and a table for a set, drives beside providers (#1827)", async ({ page }) => {
    await open(page, "/storage-costs");
    const all = page.getByTestId("cost-table-all");
    await expect(all).toBeVisible();
    await expect(all.getByRole("columnheader", { name: /Samsung 990 PRO/ })).toBeVisible();
    await expect(all.getByRole("columnheader", { name: /backblaze\/b2/ })).toBeVisible();
    await expect(page.getByTestId("cost-table-production/postgres-primary")).toBeVisible();
    await page.waitForTimeout(600);
  });

  test("a missing price reads missing, with its reason, and copies and places sit beside the price (#1827)", async ({ page }) => {
    await open(page, "/storage-costs");
    const all = page.getByTestId("cost-table-all");
    await expect(all.getByText("missing").first()).toBeVisible();
    await expect(all).toContainText("no price has been entered for this drive");
    await expect(all.getByRole("row", { name: /copies/i })).toBeVisible();
    await expect(all.getByRole("row", { name: /places/i })).toBeVisible();
    await page.waitForTimeout(600);
  });

  test("the date of the price file is on the page (#1827)", async ({ page }) => {
    await open(page, "/storage-costs");
    await expect(page.getByTestId("price-file-date")).toContainText("2026-12-24");
    await page.waitForTimeout(600);
  });

  test("the tables scroll inside their frame and the page does not at 360px (#1827)", async ({ page }) => {
    await page.setViewportSize({ width: 360, height: 800 });
    await open(page, "/storage-costs");
    await expect(page.getByTestId("cost-table-all")).toBeVisible();
    const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
    expect(overflow, "sideways scroll in px").toBeLessThanOrEqual(0);
    const frame = page.getByTestId("cost-table-all").locator("xpath=ancestor::*[contains(@class,'table-scroll')][1]");
    const scrolls = await frame.evaluate((e) => e.scrollWidth > e.clientWidth);
    expect(scrolls).toBe(true);
  });

  test("the drive and cost settings sit on the Settings page and fit 360px (#1826, #1827)", async ({ page }) => {
    await page.setViewportSize({ width: 360, height: 800 });
    await open(page, "/settings");
    await expect(page.getByLabel("Device 1 path")).toBeVisible();
    await expect(page.getByLabel("Power price per kWh")).toBeVisible();
    const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
    expect(overflow, "sideways scroll in px").toBeLessThanOrEqual(0);
  });

  for (const theme of ["light", "dark"] as const) {
    test(`the page meets WCAG AA in the ${theme} theme (#1827)`, async ({ page }) => {
      await open(page, "/storage-costs");
      await expect(page.getByTestId("cost-table-all")).toBeVisible();
      await setTheme(page, theme);
      expect(await measureContrast(page, `#1827 costs page, ${theme}`, "main")).toEqual([]);
    });

    test(`the settings cards meet WCAG AA in the ${theme} theme (#1826, #1827)`, async ({ page }) => {
      await open(page, "/settings");
      await expect(page.getByLabel("Device 1 path")).toBeVisible();
      await setTheme(page, theme);
      expect(await measureContrast(page, `#1826 drive settings, ${theme}`, '[data-testid="drive-settings"]')).toEqual([]);
      expect(await measureContrast(page, `#1827 price settings, ${theme}`, '[data-testid="cost-settings"]')).toEqual([]);
    });
  }
});
