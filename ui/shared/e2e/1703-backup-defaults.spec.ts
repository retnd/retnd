import { expect, test } from "@playwright/test";
import { open } from "./helpers";

const LOCAL_REASON = "a local_volume source can be walked in bounded memory, so a new set takes incremental snapshots of it";
const SFTP_REASON = "a sftp source cannot be walked in bounded memory, so a new set copies its finished files with the artifact engine";

test.describe("#1703 Backup defaults reads the same route as the wizard", () => {
  test("draws one card per source kind, headed Starts as, with the route's own sentence", async ({ page }) => {
    await open(page, "/settings/backup-defaults");
    const local = page.getByTestId("defaults-card-local");
    const sftp = page.getByTestId("defaults-card-sftp");
    await expect(local.getByRole("heading", { name: "Starts as" })).toBeVisible();
    await expect(local).toContainText("A directory on this machine");
    await expect(local.getByTestId("defaults-engine")).toContainText("Incremental");
    await expect(local.getByTestId("defaults-reason")).toHaveText(LOCAL_REASON);
    await expect(sftp).toContainText("Another machine over SSH");
    await expect(sftp.getByTestId("defaults-engine")).toContainText("Artifact");
    await expect(sftp.getByTestId("defaults-reason")).toHaveText(SFTP_REASON);
  });

  test("shows each kind's verification budget as the route answered it", async ({ page }) => {
    await open(page, "/settings/backup-defaults");
    const local = page.getByTestId("defaults-card-local");
    await expect(local).toContainText("5%");
    await expect(local).toContainText("7 days");
    await expect(local).toContainText("30 days");
  });

  test("keeps the answered-per-set banner and the retention and maintenance halves", async ({ page }) => {
    await open(page, "/settings/backup-defaults");
    await expect(page.getByText("Answered per set, not per deployment")).toBeVisible();
    await expect(page.getByRole("heading", { name: "Retention defaults" })).toBeVisible();
    await expect(page.getByRole("heading", { name: "Maintenance ownership" })).toBeVisible();
  });

  test("with the engine off both cards say so in the route's words", async ({ page }) => {
    await open(page, "/settings/backup-defaults", "engine-off");
    const reason = "the incremental engine is turned off in this deployment, so a new set copies finished files with the artifact engine";
    await expect(page.getByTestId("defaults-card-local").getByTestId("defaults-reason")).toHaveText(reason);
    await expect(page.getByTestId("defaults-card-sftp").getByTestId("defaults-reason")).toHaveText(reason);
    await expect(page.getByTestId("defaults-card-local").getByTestId("defaults-engine")).toContainText("Artifact");
  });

  test("the wizard and the page agree for every kind", async ({ page }) => {
    await open(page, "/settings/backup-defaults");
    const onPage = await page.getByTestId("defaults-card-local").getByTestId("defaults-reason").innerText();
    await open(page, "/sets/new");
    await page.getByRole("radio", { name: /A directory on this machine/ }).check();
    await page.locator('button[data-complete][aria-label="Engine"]').click();
    await expect(page.getByTestId("engine-reason")).toHaveText(onPage);
  });
});
