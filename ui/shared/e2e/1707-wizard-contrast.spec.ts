import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";
import { measureContrast, setTheme } from "./helpers";
import { declareHome, finish, refusal, toDomainStep, toReview } from "./1707-wizard-steps";

type Surface = { name: string; selector: string; drive: (page: Page) => Promise<void> };

const surfaces: Surface[] = [
  {
    name: "domain declaration",
    selector: '[data-testid="domain-declaration"]',
    drive: async (page) => {
      await toDomainStep(page);
      await declareHome(page);
    }
  },
  {
    name: "review domain lines",
    selector: '[data-testid="review-domain"]',
    drive: async (page) => {
      await toDomainStep(page);
      await declareHome(page);
      await toReview(page);
    }
  },
  {
    name: "refusal with recovery",
    selector: '[data-testid="declaration-refusal"]',
    drive: async (page) => {
      await toDomainStep(page, "first-run-maintained-elsewhere");
      await declareHome(page);
      await toReview(page);
      await finish(page).click();
      await expect(refusal(page)).toBeVisible();
    }
  }
];

for (const theme of ["light", "dark"] as const) {
  for (const surface of surfaces) {
    test("#1707 contrast " + surface.name + " " + theme, async ({ page }) => {
      await surface.drive(page);
      await setTheme(page, theme);
      await expect(page.locator(surface.selector).first()).toBeVisible();
      expect(await measureContrast(page, surface.name + " " + theme, surface.selector)).toEqual([]);
    });
  }
}
