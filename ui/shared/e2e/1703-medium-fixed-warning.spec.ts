import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";
import { open } from "./helpers";

const medium = (page: Page) => page.getByLabel("Stored in", { exact: true });

async function openForm(page: Page, scenario = "default") {
  await open(page, "/repositories/new", scenario);
  await expect(page.getByRole("heading", { name: "Define a repository domain" })).toBeVisible();
}

test.describe("#1703 the location is fixed once a snapshot exists", () => {
  test("no medium chosen: no warning, only the sentence about this machine", async ({ page }) => {
    await openForm(page);
    await expect(page.getByTestId("medium-fixed")).toHaveCount(0);
    await expect(page.getByTestId("medium-note")).toContainText("under this deployment's backup root");
  });

  test("a medium chosen: the warning says the location is fixed once the domain holds a snapshot, and that nothing moves it", async ({ page }) => {
    await openForm(page);
    await medium(page).selectOption("offsite_s3");
    const warning = page.getByTestId("medium-fixed");
    await expect(warning).toBeVisible();
    await expect(warning).toContainText("fixed once the domain holds a snapshot");
    await expect(warning).toContainText("no way to move it");
    await expect(warning).toContainText("offsite_s3");
    await expect(page.getByTestId("medium-note")).toHaveCount(0);
  });

  test("changing the medium keeps the warning and names the one now chosen", async ({ page }) => {
    await openForm(page);
    await medium(page).selectOption("offsite_s3");
    await medium(page).selectOption("offsite_cold");
    await expect(page.getByTestId("medium-fixed")).toContainText("offsite_cold");
    await expect(page.getByTestId("medium-fixed")).not.toContainText("offsite_s3");
    await medium(page).selectOption("");
    await expect(page.getByTestId("medium-fixed")).toHaveCount(0);
  });

  test("the warning is not dismissible: there is no close control on it", async ({ page }) => {
    await openForm(page);
    await medium(page).selectOption("offsite_s3");
    await expect(page.getByTestId("medium-fixed")).toContainText("fixed once the domain holds a snapshot");
    await expect(page.getByTestId("medium-fixed").getByRole("button")).toHaveCount(0);
  });
});
