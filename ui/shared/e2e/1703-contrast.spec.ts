import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";
import { measureBorders, measureContrast, open, setTheme } from "./helpers";
import { chooseLocalDirectory, engineChoice, proveSshSource, rail } from "./1703-wizard-steps.spec";

const SET = "/sets/production/postgres-primary/snapshot-retention";

async function declareGenerated(page: Page) {
  await page.getByLabel("Domain id", { exact: true }).fill("vault");
  await page.getByRole("button", { name: "Generate one for me" }).click();
  await page.getByRole("radio", { name: /^Isolated/ }).check();
  await page.getByRole("button", { name: "Create domain" }).click();
  await expect(page).toHaveURL(/\/repositories$/);
}

type Surface = { name: string; selector: string; drive: (page: Page) => Promise<void> };

const surfaces: Surface[] = [
  {
    name: "retention plan card",
    selector: '[data-testid="retention-plan"]',
    drive: async (page) => {
      await open(page, SET);
      await expect(page.getByTestId("retention-plan")).toBeVisible();
    }
  },
  {
    name: "retention apply dialog",
    selector: '[role="dialog"]',
    drive: async (page) => {
      await open(page, SET);
      await page.getByRole("button", { name: /^Apply plan/ }).click();
      await expect(page.getByRole("dialog")).toBeVisible();
    }
  },
  {
    name: "retention apply stale",
    selector: '[role="dialog"]',
    drive: async (page) => {
      await open(page, SET, "retention-apply-stale");
      await page.getByRole("button", { name: /^Apply plan/ }).click();
      await page.getByRole("dialog").getByRole("checkbox").check();
      await page.getByRole("dialog").getByRole("button", { name: "Apply plan", exact: true }).click();
      await expect(page.getByTestId("apply-stale")).toBeVisible();
    }
  },
  {
    name: "retention apply result",
    selector: '[data-testid="apply-result"]',
    drive: async (page) => {
      await open(page, SET);
      await page.getByRole("button", { name: /^Apply plan/ }).click();
      await page.getByRole("dialog").getByRole("checkbox").check();
      await page.getByRole("dialog").getByRole("button", { name: "Apply plan", exact: true }).click();
      await expect(page.getByTestId("apply-result")).toBeVisible();
    }
  },
  {
    name: "retention apply disabled reason",
    selector: '[data-testid="apply-disabled-reason"]',
    drive: async (page) => {
      await open(page, SET, "retention-apply-nothing");
      await expect(page.getByTestId("apply-disabled-reason")).toBeVisible();
    }
  },
  {
    name: "maintenance cards",
    selector: "section.card",
    drive: async (page) => {
      await open(page, "/repositories/maintenance");
      await page.getByRole("button", { name: /^Run quick now/ }).first().click();
      await expect(page.getByTestId("maintenance-result").first()).toBeVisible();
    }
  },
  {
    name: "maintenance owner reason and claim",
    selector: "section.card",
    drive: async (page) => {
      await open(page, "/repositories/maintenance", "maintenance-unclaimed");
      await expect(page.getByTestId("maintenance-claim").first()).toBeVisible();
      await expect(page.getByTestId("maintenance-owner-reason").first()).toBeVisible();
    }
  },
  {
    name: "maintenance failed window",
    selector: '[data-testid="maintenance-result"]',
    drive: async (page) => {
      await open(page, "/repositories/maintenance", "maintenance-fails");
      await page.getByRole("button", { name: /^Run quick now/ }).first().click();
      await expect(page.getByTestId("maintenance-result").first()).toBeVisible();
    }
  },
  {
    name: "define domain generate",
    selector: "main, #root",
    drive: async (page) => {
      await open(page, "/repositories/new");
      await page.getByRole("button", { name: "Generate one for me" }).click();
      await expect(page.getByTestId("generate-explainer")).toBeVisible();
      await expect(page.getByTestId("create-disabled-reason")).toBeVisible();
    }
  },
  {
    name: "custody lines",
    selector: "table",
    drive: async (page) => {
      await open(page, "/repositories", "custody-states");
      await expect(page.getByTestId("custody")).toHaveCount(4);
    }
  },
  {
    name: "export dialog step 1",
    selector: '[role="dialog"]',
    drive: async (page) => {
      await open(page, "/repositories", "custody-states");
      await page.getByRole("row").filter({ hasText: "gen-domain" }).getByRole("button", { name: "Export\u2026" }).click();
      await expect(page.getByRole("dialog")).toBeVisible();
    }
  },
  {
    name: "export dialog gate shut",
    selector: '[role="dialog"]',
    drive: async (page) => {
      await open(page, "/repositories/new", "gate-shut");
      await declareGenerated(page);
      await page.getByRole("row").filter({ hasText: "vault" }).getByRole("button", { name: "Export\u2026" }).click();
      await expect(page.getByRole("dialog").locator("[data-gate-notice]")).toBeVisible();
    }
  },
  {
    name: "export dialog password",
    selector: '[role="dialog"]',
    drive: async (page) => {
      await open(page, "/repositories/new", "local-account-profile");
      await declareGenerated(page);
      await page.getByRole("row").filter({ hasText: "vault" }).getByRole("button", { name: "Export\u2026" }).click();
      await expect(page.getByRole("dialog").getByLabel("Your password")).toBeVisible();
    }
  },
  {
    name: "export dialog step 2",
    selector: '[role="dialog"]',
    drive: async (page) => {
      await open(page, "/repositories", "custody-states");
      await page.getByRole("row").filter({ hasText: "exp-domain" }).getByRole("button", { name: "Confirm kept\u2026" }).click();
      await expect(page.getByRole("dialog")).toBeVisible();
    }
  },
  {
    name: "engine off notice",
    selector: '[data-testid="engine-off-notice"]',
    drive: async (page) => {
      await open(page, "/repositories", "engine-off");
      await expect(page.getByTestId("engine-off-notice")).toBeVisible();
    }
  },
  {
    name: "wizard engine step",
    selector: "main, #root",
    drive: async (page) => {
      await open(page, "/sets/new");
      await chooseLocalDirectory(page);
      await rail(page, "Engine").click();
      await expect(page.getByTestId("engine-suggested")).toBeVisible();
    }
  },
  {
    name: "wizard incremental on ssh notice",
    selector: '[data-testid="engine-ssh-incremental-notice"]',
    drive: async (page) => {
      await open(page, "/sets/new");
      await proveSshSource(page);
      await rail(page, "Engine").click();
      await engineChoice(page, "kopia").check();
      await expect(page.getByTestId("engine-ssh-incremental-notice")).toBeVisible();
    }
  },
  {
    name: "wizard no domains",
    selector: '[data-testid="domain-none"]',
    drive: async (page) => {
      await open(page, "/sets/new", "empty");
      await chooseLocalDirectory(page);
      await rail(page, "Repository").click();
      await expect(page.getByTestId("domain-none")).toBeVisible();
    }
  },
  {
    name: "defaults cards",
    selector: '[data-testid="defaults-card-local"], [data-testid="defaults-card-sftp"]',
    drive: async (page) => {
      await open(page, "/settings/backup-defaults");
      await expect(page.getByTestId("defaults-card-local")).toBeVisible();
    }
  }
];

for (const theme of ["light", "dark"] as const) {
  for (const s of surfaces) {
    test("#1703 contrast, " + s.name + " (" + theme + ")", async ({ page }) => {
      await s.drive(page);
      await setTheme(page, theme);
      expect(await measureContrast(page, "1703 " + s.name + " " + theme, s.selector)).toEqual([]);
      expect(await measureBorders(page, "1703 " + s.name + " " + theme, s.selector + " button, " + s.selector + " input")).toEqual([]);
    });
  }
}
