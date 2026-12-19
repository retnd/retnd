import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";
import { preselectTheme } from "./helpers";
import { declareHome, echo, finish, refusal, toDomainStep, toReview } from "./1707-wizard-steps";

test.describe.configure({ timeout: 120_000 });
test.use({ viewport: { width: 1280, height: 900 } });

const beat = async (page: Page, ms = 900) => {
  await page.mouse.move(2, 2);
  await page.waitForTimeout(ms);
};

const flows: { name: string; run: (page: Page) => Promise<void> }[] = [
  {
    name: "wizard-declares",
    run: async (page) => {
      await toDomainStep(page);
      await beat(page, 1500);
      await declareHome(page);
      await page.getByTestId("domain-declaration").scrollIntoViewIfNeeded();
      await beat(page, 2200);
      await toReview(page);
      await page.getByTestId("review-domain").scrollIntoViewIfNeeded();
      await beat(page, 2600);
      await echo(page).scrollIntoViewIfNeeded();
      await beat(page, 2000);
      await finish(page).click();
      await expect(page).toHaveURL(/\/sets$/);
      await beat(page, 1500);
    }
  },
  {
    name: "wizard-recovery",
    run: async (page) => {
      await toDomainStep(page, "first-run-maintained-elsewhere");
      await declareHome(page);
      await toReview(page);
      await finish(page).click();
      await refusal(page).scrollIntoViewIfNeeded();
      await beat(page, 2600);
      await refusal(page).getByRole("button", { name: "Name its existing passphrase" }).click();
      await page.getByTestId("domain-declaration").scrollIntoViewIfNeeded();
      await page.getByLabel("Passphrase file on this machine").fill("/srv/exported/home.passphrase");
      await beat(page, 2200);
      await toReview(page);
      await page.getByTestId("review-domain").scrollIntoViewIfNeeded();
      await beat(page, 2200);
      await finish(page).click();
      await expect(page).toHaveURL(/\/sets$/);
      await beat(page, 1500);
    }
  }
];

for (const theme of ["light", "dark"] as const) {
  for (const flow of flows) {
    test("#1707 walkthrough " + flow.name + " " + theme, async ({ page }) => {
      await preselectTheme(page, theme);
      await flow.run(page);
    });
  }
}
