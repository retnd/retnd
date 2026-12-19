import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";
import { measureBorders, measureContrast, open, setTheme } from "./helpers";

const medium = (page: Page) => page.getByLabel("Stored in", { exact: true });

async function openForm(page: Page, scenario = "default") {
  await open(page, "/repositories/new", scenario);
  await expect(page.getByRole("heading", { name: "Define a repository domain" })).toBeVisible();
}

type Surface = { name: string; scenario: string; selector: string; drive: (page: Page) => Promise<void> };

const surfaces: Surface[] = [
  {
    name: "the select and its note, nothing chosen",
    scenario: "default",
    selector: '[data-testid="medium-field"]',
    drive: async (page) => {
      await expect(page.getByTestId("medium-note")).toBeVisible();
    }
  },
  {
    name: "the fixed-location warning",
    scenario: "default",
    selector: '[data-testid="medium-field"]',
    drive: async (page) => {
      await medium(page).selectOption("offsite_s3");
      await expect(page.getByTestId("medium-fixed")).toBeVisible();
    }
  },
  {
    name: "the no-medium line",
    scenario: "medium-none",
    selector: '[data-testid="medium-field"]',
    drive: async (page) => {
      await expect(page.getByTestId("medium-none")).toBeVisible();
    }
  },
  {
    name: "the terminal line with a medium",
    scenario: "default",
    selector: "code.mono",
    drive: async (page) => {
      await medium(page).selectOption("offsite_s3");
    }
  }
];

for (const theme of ["light", "dark"] as const) {
  for (const s of surfaces) {
    test("#1703 medium contrast: " + s.name + " (" + theme + ")", async ({ page }) => {
      await openForm(page, s.scenario);
      await s.drive(page);
      await setTheme(page, theme);
      await expect(page.locator(s.selector).first()).toBeVisible();
      expect(await measureContrast(page, "1703 medium " + s.name + " " + theme, s.selector)).toEqual([]);
      if (s.scenario === "default" && s.name.startsWith("the select")) {
        expect(await measureBorders(page, "1703 medium select edge " + theme, '[data-testid="medium-field"] select')).toEqual([]);
      }
    });
  }
}
