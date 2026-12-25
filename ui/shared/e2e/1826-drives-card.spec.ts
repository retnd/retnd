import { expect, test } from "@playwright/test";
import { measureContrast, open, setTheme } from "./helpers";

test.describe("#1826 the drives on the Assurance page", () => {
  test("each drive shows its model, lifetime totals, health and years left (#1826)", async ({ page }) => {
    await open(page, "/");
    const nvme = page.getByTestId("drive-nvme0");
    await expect(nvme).toBeVisible();
    await expect(nvme).toContainText("Samsung 990 PRO 1TB");
    await expect(nvme).toContainText("48.2 TB read");
    await expect(nvme).toContainText("31.4 TB written");
    await expect(nvme.getByTestId("drive-years")).toHaveText("6.2 ± 1.1 years");
    await expect(nvme.getByTestId("drive-basis")).toContainText("weekly writes");
    await page.waitForTimeout(600);
  });

  test("a hard disk shows its workload and never years (#1826)", async ({ page }) => {
    await open(page, "/");
    const hdd = page.getByTestId("drive-sdb");
    await expect(hdd).toContainText("38.4 TB");
    await expect(hdd).toContainText("180 TB");
    await expect(hdd.getByTestId("drive-years")).toHaveCount(0);
    await page.waitForTimeout(600);
  });

  test("a virtual disk says not available (#1826)", async ({ page }) => {
    await open(page, "/");
    await expect(page.getByTestId("drive-vda")).toContainText("not available");
    await page.waitForTimeout(600);
  });

  test("a device that was not passed in says how to allow it (#1826)", async ({ page }) => {
    await open(page, "/", "drives-missing");
    await expect(page.getByTestId("drive-nvme0").getByTestId("drive-missing")).toContainText("--device /dev/nvme0");
    await page.waitForTimeout(600);
  });

  test("the card does not push a 360px screen sideways (#1826)", async ({ page }) => {
    await page.setViewportSize({ width: 360, height: 800 });
    await open(page, "/");
    await expect(page.getByTestId("drive-nvme0")).toBeVisible();
    const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
    expect(overflow, "sideways scroll in px").toBeLessThanOrEqual(0);
    const box = await page.getByTestId("drives-card").boundingBox();
    expect(box!.width).toBeLessThanOrEqual(360);
  });

  for (const theme of ["light", "dark"] as const) {
    test(`the card meets WCAG AA in the ${theme} theme (#1826)`, async ({ page }) => {
      await open(page, "/");
      await expect(page.getByTestId("drive-nvme0")).toBeVisible();
      await setTheme(page, theme);
      expect(await measureContrast(page, `#1826 drives card, ${theme}`, '[data-testid="drives-card"]')).toEqual([]);
    });
  }
});
