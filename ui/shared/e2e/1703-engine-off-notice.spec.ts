import { expect, test } from "@playwright/test";
import { open } from "./helpers";

const SERVER = "incremental_engine.enabled is false in config.yaml";
const TITLE = "Incremental backup is turned off in this deployment";
const KEEPS = "Artifact backup sets keep working";

test.describe("#1703 the gate notice says somebody turned the engine off", () => {
  for (const [name, path] of [
    ["the repository list", "/repositories"],
    ["the maintenance page", "/repositories/maintenance"]
  ] as const) {
    test("on " + name + " it is an info banner with the server's own sentence and what keeps working", async ({ page }) => {
      await open(page, path, "engine-off");
      const notice = page.getByTestId("engine-off-notice");
      await expect(notice).toBeVisible();
      await expect(notice).toHaveAttribute("data-tone", "info");
      await expect(notice).toContainText(TITLE);
      await expect(notice).toContainText(SERVER);
      await expect(notice).toContainText(KEEPS);
      await expect(notice).toContainText("incremental sets, and their snapshots, retention, maintenance and restores, are refused");
    });
  }

  test("Define a repository domain shows it in place when the create is refused, keeping what was typed", async ({ page }) => {
    await open(page, "/repositories/new", "engine-off");
    await page.getByLabel("Domain id", { exact: true }).fill("vault");
    await page.getByLabel(/Passphrase file on this NAS/).fill("/etc/retnd/vault.passphrase");
    await page.getByRole("radio", { name: /^Isolated/ }).check();
    await page.getByRole("button", { name: "Create domain" }).click();
    const notice = page.getByTestId("engine-off-notice");
    await expect(notice).toHaveAttribute("data-tone", "info");
    await expect(notice).toContainText(TITLE);
    await expect(notice).toContainText(SERVER);
    await expect(notice).toContainText(KEEPS);
    await expect(page.getByLabel("Domain id", { exact: true })).toHaveValue("vault");
  });

  test("the old reminder to switch it on is gone", async ({ page }) => {
    await open(page, "/repositories", "engine-off");
    await expect(page.getByText(/Nothing is needed here until you turn it on/)).toHaveCount(0);
    await expect(page.getByText("No repository domains yet")).toHaveCount(0);
  });

  test("the snapshot retention page shows it when the read answers INCREMENTAL_ENGINE_DISABLED", async ({ page }) => {
    await open(page, "/sets/production/postgres-primary/snapshot-retention", "engine-off");
    await expect(page.getByTestId("engine-off-notice")).toContainText(TITLE);
  });

  test("it is not shown when the engine is on", async ({ page }) => {
    await open(page, "/repositories");
    await expect(page.getByTestId("engine-off-notice")).toHaveCount(0);
  });

  test("the destructive-gate notice is a different thing and keeps its own words", async ({ page }) => {
    await open(page, "/sets/production/postgres-primary/snapshot-retention", "gate-shut");
    await expect(page.locator("[data-gate-notice]")).toBeVisible();
    await expect(page.getByTestId("engine-off-notice")).toHaveCount(0);
  });
});
