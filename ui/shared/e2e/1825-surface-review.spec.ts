import { expect, test } from "@playwright/test";
import { measureContrast, open, setTheme } from "./helpers";

const widths = [
  { name: "1280", width: 1280, height: 900 },
  { name: "360", width: 360, height: 800 }
];

for (const w of widths) {
  for (const theme of ["light", "dark"] as const) {
    test("#1825 the reading's age on a drive whose latest attempt failed, " + w.name + "px, " + theme, async ({ page }) => {
      await page.setViewportSize({ width: w.width, height: w.height });
      await open(page, "/", "drives-stale");
      const line = page.getByTestId("drive-nvme0").getByTestId("drive-reading-age");
      await expect(line).toBeVisible();
      await expect(line).toContainText("did not give a reading");
      await setTheme(page, theme);
      const overflow = await page.evaluate(() => document.documentElement.scrollWidth - document.documentElement.clientWidth);
      expect(overflow, "sideways scroll in px").toBeLessThanOrEqual(0);
      expect(await measureContrast(page, "1825 drives card stale " + w.name + " " + theme, '[data-testid="drives-card"]')).toEqual([]);
    });

    test("#1825 the reads card says its window and its pace, " + w.name + "px, " + theme, async ({ page }) => {
      await page.setViewportSize({ width: w.width, height: w.height });
      await open(page, "/settings", "default");
      const card = page.locator('[data-testid="assurance-reads"]').first();
      await expect(card).toBeVisible();
      await expect(card.getByTestId("reads-budget")).toContainText("left in the last 24 hours");
      await setTheme(page, theme);
      expect(await card.evaluate((el) => el.scrollWidth - el.clientWidth), "sideways scroll inside the card in px").toBeLessThanOrEqual(0);
      expect((await card.boundingBox())!.width).toBeLessThanOrEqual(w.width);
      expect(await measureContrast(page, "1825 reads card " + w.name + " " + theme, '[data-testid="assurance-reads"]')).toEqual([]);
    });
  }
}
