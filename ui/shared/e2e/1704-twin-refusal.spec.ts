import { expect, test } from "@playwright/test";
import { open } from "./helpers";
import { DOMAIN, OLD, SFTP_SENTENCE, createTwin, showPlan } from "./1704-twin-steps";

test.describe("#1704 an SFTP set is refused with the sentence the engine gives", () => {
  test("shows the capability sentence verbatim and the advice", async ({ page }) => {
    await open(page, "/sets/" + OLD + "/twin");
    await page.getByLabel("Repository domain").selectOption(DOMAIN);
    await showPlan(page).click();
    const refusal = page.getByTestId("twin-refusal");
    await expect(refusal).toBeVisible();
    await expect(refusal.getByTestId("twin-refusal-sentence")).toHaveText(SFTP_SENTENCE);
    await expect(refusal).toContainText("BACKUP_SET_TWIN_SOURCE_NOT_WALKABLE");
  });

  test("offers no plan and no create, and says the artifact engine is the right one", async ({ page }) => {
    await open(page, "/sets/" + OLD + "/twin");
    await page.getByLabel("Repository domain").selectOption(DOMAIN);
    await showPlan(page).click();
    await expect(page.getByTestId("twin-refusal")).toBeVisible();
    await expect(page.getByTestId("twin-plan")).toHaveCount(0);
    await expect(createTwin(page)).toHaveCount(0);
    await expect(page.getByTestId("twin-refusal")).toContainText("keep the artifact engine");
  });
});
