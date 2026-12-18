import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";
import { open, preselectTheme } from "./helpers";
import { engineChoice, kind, proveSshSource, rail } from "./1703-wizard-steps.spec";

test.describe.configure({ timeout: 120_000 });
test.use({ viewport: { width: 1280, height: 900 } });

const beat = async (page: Page, ms = 800) => {
  await page.mouse.move(2, 2);
  await page.waitForTimeout(ms);
};
const SET = "/sets/production/postgres-primary/snapshot-retention";

type Flow = { name: string; run: (page: Page) => Promise<void> };

const flows: Flow[] = [
  {
    name: "wizard-engine",
    run: async (page) => {
      await open(page, "/sets/new");
      await beat(page);
      await kind(page, "local").check();
      await beat(page);
      await page.getByLabel("Backup set name").fill("photos");
      await page.getByLabel("Directory to back up").fill("/srv/photos");
      await beat(page);
      await rail(page, "Connection test").click();
      await beat(page, 1400);
      await rail(page, "Engine").click();
      await expect(page.getByTestId("engine-suggested")).toBeVisible();
      await beat(page, 2200);
      await rail(page, "Source").click();
      await kind(page, "ssh").check();
      await proveSshSource(page);
      await rail(page, "Engine").click();
      await beat(page, 1800);
      await engineChoice(page, "kopia").check();
      await expect(page.getByTestId("engine-ssh-incremental-notice")).toBeVisible();
      await beat(page, 2600);
    }
  },
  {
    name: "backup-defaults",
    run: async (page) => {
      await open(page, "/settings/backup-defaults");
      await expect(page.getByTestId("defaults-card-local")).toBeVisible();
      await beat(page, 2600);
      await page.getByTestId("defaults-card-sftp").scrollIntoViewIfNeeded();
      await beat(page, 2600);
    }
  },
  {
    name: "retention-apply",
    run: async (page) => {
      await open(page, SET);
      await expect(page.getByTestId("retention-plan")).toBeVisible();
      await beat(page, 1800);
      await page.getByRole("button", { name: /^Apply plan/ }).click();
      await beat(page, 1800);
      await page.getByRole("dialog").getByRole("checkbox").check();
      await beat(page, 1000);
      await page.getByRole("dialog").getByRole("button", { name: "Apply plan", exact: true }).click();
      await expect(page.getByTestId("apply-result")).toBeVisible();
      await beat(page, 2800);
    }
  },
  {
    name: "retention-apply-stale",
    run: async (page) => {
      await open(page, SET, "retention-apply-stale");
      await page.getByRole("button", { name: /^Apply plan/ }).click();
      await beat(page, 1200);
      await page.getByRole("dialog").getByRole("checkbox").check();
      await page.getByRole("dialog").getByRole("button", { name: "Apply plan", exact: true }).click();
      await expect(page.getByTestId("apply-stale")).toBeVisible();
      await beat(page, 3000);
    }
  },
  {
    name: "maintenance",
    run: async (page) => {
      await open(page, "/repositories/maintenance");
      await expect(page.getByTestId("maintenance-schedule").first()).toBeVisible();
      await beat(page, 1600);
      await page.getByRole("button", { name: /^Run quick now/ }).first().click();
      await expect(page.getByTestId("maintenance-result").first()).toBeVisible();
      await beat(page, 1800);
      await page.getByRole("button", { name: /^Run full now/ }).first().click();
      await beat(page, 1600);
      await page.getByRole("dialog").getByRole("button", { name: "Run full window" }).click();
      await expect(page.getByTestId("maintenance-result").first()).toContainText("Full window");
      await beat(page, 2400);
      await page.getByTestId("maintenance-owner-reason").scrollIntoViewIfNeeded();
      await beat(page, 2600);
    }
  },
  {
    name: "define-domain",
    run: async (page) => {
      await open(page, "/repositories/new");
      await beat(page);
      await page.getByLabel("Domain id", { exact: true }).fill("vault");
      await page.getByRole("button", { name: "Generate one for me" }).click();
      await beat(page, 1800);
      await page.getByRole("radio", { name: /^Isolated/ }).check();
      await beat(page, 1200);
      await page.getByRole("button", { name: "Create domain" }).click();
      await expect(page.getByTestId("custody")).toHaveCount(4);
      await beat(page, 1800);
      const row = page.getByRole("row").filter({ has: page.getByText("vault", { exact: true }) });
      await row.getByRole("button", { name: "Export\u2026" }).click();
      await page.getByLabel("Write the file to", { exact: true }).fill("/config/exports/vault.passphrase");
      await beat(page, 1800);
      await page.getByRole("dialog").getByRole("button", { name: "Export", exact: true }).click();
      await expect(page.getByTestId("export-step")).toBeVisible();
      await beat(page, 1600);
      await page.getByRole("checkbox").check();
      await beat(page, 800);
      await page.getByRole("button", { name: "Confirm it is kept" }).click();
      await expect(row.getByTestId("custody")).toHaveAttribute("data-state", "confirmed");
      await beat(page, 2400);
    }
  },
  {
    name: "engine-off",
    run: async (page) => {
      await open(page, "/repositories", "engine-off");
      await expect(page.getByTestId("engine-off-notice")).toBeVisible();
      await beat(page, 3200);
    }
  }
];

for (const theme of ["light", "dark"] as const) {
  for (const flow of flows) {
    test("#1703 walkthrough " + flow.name + " " + theme, async ({ page }) => {
      await preselectTheme(page, theme);
      await flow.run(page);
    });
  }
}
