import { expect, test } from "@playwright/test";
import { measureContrast, open, setTheme } from "./helpers";

const surfaces = [
  { name: "settings card", scenario: "default", path: "/settings#assurance", selector: '[data-testid="read-cost"]' },
  { name: "settings card ssd", scenario: "io-ssd", path: "/settings#assurance", selector: '[data-testid="read-cost"]' },
  { name: "reads card", scenario: "default", path: "/settings#assurance", selector: '[data-testid="assurance-reads"]' },
  { name: "reads card warning", scenario: "io-budget-short", path: "/settings#assurance", selector: '[data-testid="assurance-reads"]' }
];

for (const theme of ["light", "dark"] as const) {
  for (const s of surfaces) {
    test("#1825 contrast, " + s.name + ", " + theme, async ({ page }) => {
      await open(page, s.path, s.scenario);
      await expect(page.locator(s.selector).first()).toBeVisible();
      await setTheme(page, theme);
      expect(await measureContrast(page, "1825 " + s.name + " " + theme, s.selector)).toEqual([]);
    });
  }
}
