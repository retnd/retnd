import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";
import { measureBorders, measureContrast, open, setTheme } from "./helpers";
import { DOMAIN, LOCAL, LOCAL_READ_ONLY, OLD, applyWith, confirmDialog, createTwin, planWith, showPlan } from "./1704-twin-steps";

type Surface = { name: string; selector: string; drive: (page: Page) => Promise<void> };

const surfaces: Surface[] = [
  {
    name: "twin form",
    selector: '[data-testid="twin-form"]',
    drive: async (page) => {
      await open(page, "/sets/" + OLD + "/twin", LOCAL);
      await page.getByLabel("Repository domain").selectOption(DOMAIN);
      await expect(page.getByLabel("Name of the twin (optional)")).toBeVisible();
    }
  },
  {
    name: "twin plan",
    selector: '[data-testid="twin-plan"]',
    drive: async (page) => {
      await planWith(page, LOCAL);
    }
  },
  {
    name: "delete from source line",
    selector: '[data-testid="twin-delete-from-source"]',
    drive: async (page) => {
      await planWith(page, LOCAL);
      await expect(page.getByTestId("twin-delete-from-source")).toBeVisible();
    }
  },
  {
    name: "destructive confirmation",
    selector: '[role="dialog"]',
    drive: async (page) => {
      await planWith(page, LOCAL);
      await createTwin(page).click();
      await expect(confirmDialog(page)).toBeVisible();
    }
  },
  {
    name: "plain confirmation",
    selector: '[role="dialog"]',
    drive: async (page) => {
      await planWith(page, LOCAL_READ_ONLY);
      await createTwin(page).click();
      await expect(confirmDialog(page)).toBeVisible();
    }
  },
  {
    name: "twin result",
    selector: '[data-testid="twin-result"]',
    drive: async (page) => {
      await applyWith(page, LOCAL_READ_ONLY);
    }
  },
  {
    name: "comparison",
    selector: '[data-testid="twin-compare"]',
    drive: async (page) => {
      await applyWith(page, LOCAL);
      await expect(page.getByTestId("twin-compare")).toBeVisible();
    }
  },
  {
    name: "sftp refusal",
    selector: '[data-testid="twin-refusal"]',
    drive: async (page) => {
      await open(page, "/sets/" + OLD + "/twin");
      await page.getByLabel("Repository domain").selectOption(DOMAIN);
      await showPlan(page).click();
      await expect(page.getByTestId("twin-refusal")).toBeVisible();
    }
  },
  {
    name: "engine off",
    selector: '[data-testid="engine-off-notice"]',
    drive: async (page) => {
      await open(page, "/sets/" + OLD + "/twin", "engine-off");
      await expect(page.getByTestId("engine-off-notice")).toBeVisible();
    }
  }
];

for (const theme of ["light", "dark"] as const) {
  for (const s of surfaces) {
    test("#1704 contrast, " + s.name + " (" + theme + ")", async ({ page }) => {
      await s.drive(page);
      await setTheme(page, theme);
      expect(await measureContrast(page, "1704 " + s.name + " " + theme, s.selector)).toEqual([]);
      expect(await measureBorders(page, "1704 " + s.name + " " + theme, s.selector + " input, " + s.selector + " select")).toEqual([]);
    });
  }
}
