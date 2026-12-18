import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";
import { open, preselectTheme } from "./helpers";
import { DOMAIN, LOCAL, LOCAL_READ_ONLY, OLD, confirmCreate, confirmDialog, createTwin, showPlan } from "./1704-twin-steps";

test.describe.configure({ timeout: 120_000 });
test.use({ viewport: { width: 1280, height: 900 } });

const beat = async (page: Page, ms = 800) => {
  await page.mouse.move(2, 2);
  await page.waitForTimeout(ms);
};

type Flow = { name: string; run: (page: Page) => Promise<void> };

const flows: Flow[] = [
  {
    name: "plan",
    run: async (page) => {
      await open(page, "/sets/" + OLD, LOCAL);
      await beat(page, 1400);
      await page.getByRole("button", { name: "Twin as incremental" }).click();
      await beat(page);
      await page.getByLabel("Repository domain").selectOption(DOMAIN);
      await beat(page, 1200);
      await showPlan(page).click();
      await expect(page.getByTestId("twin-plan")).toBeVisible();
      await beat(page, 2400);
      await page.getByTestId("twin-delete-from-source").scrollIntoViewIfNeeded();
      await beat(page, 2800);
      await page.getByTestId("twin-first-run").scrollIntoViewIfNeeded();
      await beat(page, 2400);
    }
  },
  {
    name: "create",
    run: async (page) => {
      await open(page, "/sets/" + OLD + "/twin", LOCAL);
      await page.getByLabel("Repository domain").selectOption(DOMAIN);
      await beat(page, 1000);
      await showPlan(page).click();
      await expect(page.getByTestId("twin-plan")).toBeVisible();
      await beat(page, 1600);
      await createTwin(page).click();
      await beat(page, 2200);
      await confirmDialog(page).getByRole("checkbox").check();
      await beat(page, 1000);
      await confirmCreate(page).click();
      await expect(page.getByTestId("twin-result")).toBeVisible();
      await beat(page, 2600);
    }
  },
  {
    name: "compare",
    run: async (page) => {
      await open(page, "/sets/" + OLD + "/twin", LOCAL_READ_ONLY);
      await page.getByLabel("Repository domain").selectOption(DOMAIN);
      await showPlan(page).click();
      await expect(page.getByTestId("twin-plan")).toBeVisible();
      await beat(page, 1200);
      await createTwin(page).click();
      await beat(page, 1400);
      await confirmCreate(page).click();
      await expect(page.getByTestId("twin-compare")).toBeVisible();
      await page.getByTestId("twin-compare").scrollIntoViewIfNeeded();
      await beat(page, 3200);
    }
  },
  {
    name: "sftp-refusal",
    run: async (page) => {
      await open(page, "/sets/" + OLD + "/twin");
      await beat(page);
      await page.getByLabel("Repository domain").selectOption(DOMAIN);
      await beat(page, 1000);
      await showPlan(page).click();
      await expect(page.getByTestId("twin-refusal")).toBeVisible();
      await beat(page, 3600);
    }
  }
];

for (const theme of ["light", "dark"] as const) {
  for (const flow of flows) {
    test("#1704 walkthrough " + flow.name + " " + theme, async ({ page }) => {
      await preselectTheme(page, theme);
      await flow.run(page);
    });
  }
}
