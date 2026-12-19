import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";
import { open, preselectTheme } from "./helpers";

test.describe.configure({ timeout: 120_000 });
test.use({ viewport: { width: 1280, height: 900 } });

const beat = async (page: Page, ms = 800) => {
  await page.mouse.move(2, 2);
  await page.waitForTimeout(ms);
};

const medium = (page: Page) => page.getByLabel("Stored in", { exact: true });

async function fillRequired(page: Page) {
  await page.getByLabel("Domain id", { exact: true }).fill("offsite-s3");
  await beat(page, 500);
  await page.getByRole("button", { name: "Generate one for me" }).click();
  await page.getByRole("radio", { name: /^Shared/ }).check();
  await beat(page, 600);
}

type Flow = { name: string; run: (page: Page) => Promise<void> };

const flows: Flow[] = [
  {
    name: "choose",
    run: async (page) => {
      await open(page, "/repositories/new");
      await expect(medium(page)).toBeVisible();
      await fillRequired(page);
      await medium(page).scrollIntoViewIfNeeded();
      await beat(page, 1600);
      await medium(page).selectOption("offsite_s3");
      await expect(page.getByTestId("medium-fixed")).toBeVisible();
      await beat(page, 2400);
      await page.getByRole("button", { name: "Create domain" }).scrollIntoViewIfNeeded();
      await beat(page, 2800);
    }
  },
  {
    name: "declare",
    run: async (page) => {
      await open(page, "/repositories/new");
      await expect(medium(page)).toBeVisible();
      await fillRequired(page);
      await medium(page).selectOption("offsite_s3");
      await beat(page, 1400);
      await page.getByRole("button", { name: "Create domain" }).click();
      await expect(page.getByText(/stored in the bucket of storage medium offsite_s3/)).toBeVisible();
      await page.getByText(/stored in the bucket of storage medium offsite_s3/).scrollIntoViewIfNeeded();
      await beat(page, 3200);
    }
  },
  {
    name: "none-declared",
    run: async (page) => {
      await open(page, "/repositories/new", "medium-none");
      await expect(page.getByTestId("medium-none")).toBeVisible();
      await medium(page).scrollIntoViewIfNeeded();
      await beat(page, 3600);
    }
  },
  {
    name: "refused",
    run: async (page) => {
      await open(page, "/repositories/new", "medium-refused");
      await expect(medium(page)).toBeVisible();
      await fillRequired(page);
      await medium(page).selectOption("offsite_s3");
      await beat(page, 1200);
      await page.getByRole("button", { name: "Create domain" }).click();
      await expect(page.getByText("This deployment refused the declaration")).toBeVisible();
      await page.getByText("This deployment refused the declaration").scrollIntoViewIfNeeded();
      await beat(page, 3200);
    }
  }
];

for (const theme of ["light", "dark"] as const) {
  for (const flow of flows) {
    test("#1703 medium walkthrough " + flow.name + " " + theme, async ({ page }) => {
      await preselectTheme(page, theme);
      await flow.run(page);
    });
  }
}
