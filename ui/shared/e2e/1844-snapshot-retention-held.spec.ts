import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";
import { measureContrast, open, setTheme } from "./helpers";

const SET = "/sets/production/postgres-primary/snapshot-retention";
const SCENARIO = "snapshot-read-held";

async function applyThePlan(page: Page) {
  await page.getByRole("button", { name: /^Apply plan/ }).click();
  await page.getByRole("dialog").getByRole("checkbox").check();
  await page.getByRole("dialog").getByRole("button", { name: "Apply plan", exact: true }).click();
}

test.describe("#1844 a read that holds the deletes is not reported as an apply", () => {
  test("the plan names the restore point that is read before the first delete", async ({ page }) => {
    await open(page, SET, SCENARIO);
    await expect(page.getByTestId("restore-point-read")).toContainText("read in full");
  });

  test("a 202 apply says it is reading, then says nothing was deleted and why", async ({ page }) => {
    await open(page, SET, SCENARIO);
    await applyThePlan(page);

    await expect(page.getByTestId("apply-reading")).toContainText("Nothing is deleted until that read is done");
    const held = page.getByTestId("apply-held");
    await expect(held).toContainText("Nothing was deleted", { timeout: 10_000 });
    await expect(held).toContainText("found damage");
    await expect(page.getByTestId("apply-result")).toHaveCount(0);
    await expect(page.getByTestId("apply-reading")).toHaveCount(0);
  });

  for (const theme of ["light", "dark"] as const) {
    test("the reading and held notices meet contrast in the " + theme + " theme", async ({ page }) => {
      await open(page, SET, SCENARIO);
      await setTheme(page, theme);
      await applyThePlan(page);
      await expect(page.getByTestId("apply-reading")).toBeVisible();
      expect(await measureContrast(page, "1844 reading " + theme, '[data-testid="apply-reading"]')).toEqual([]);
      await expect(page.getByTestId("apply-held")).toBeVisible({ timeout: 10_000 });
      expect(await measureContrast(page, "1844 held " + theme, '[data-testid="apply-held"]')).toEqual([]);
    });
  }
});

test.describe("#1859 a refusal because an earlier read is still running", () => {
  test("shows the server's message with a full stop before the line that nothing was deleted, and offers Preview again", async ({ page }) => {
    await open(page, SET, "retention-read-still-running");
    await applyThePlan(page);

    const notice = page.getByRole("dialog").getByTestId("apply-busy");
    await expect(notice).toContainText("is still running, so no new read is started");
    await expect(notice).toContainText("restarts. Nothing was deleted.");
    await expect(notice).not.toContainText("snapshotretention:");
    await expect(page.getByRole("dialog").getByRole("button", { name: "Preview again" })).toBeVisible();
    await expect(page.getByRole("dialog").getByRole("button", { name: "Apply plan", exact: true })).toHaveCount(0);
  });
});
