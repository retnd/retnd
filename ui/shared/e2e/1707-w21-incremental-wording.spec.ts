import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";
import { chooseLocalDirectory, engineChoice, rail } from "./1703-wizard-steps";
import { open } from "./helpers";

const tick = (page: Page) => page.getByRole("checkbox", { name: /remote backup will be removed only after/i });

async function toRetention(page: Page, engine: "artifact" | "kopia") {
  await open(page, "/sets/new");
  await chooseLocalDirectory(page, "photos", "/srv/photos");
  await rail(page, "Engine").click();
  await engineChoice(page, engine).check();
  if (engine === "kopia") {
    await rail(page, "Repository").click();
    await page.getByRole("radio", { name: /primary-nas/ }).check();
  }
  await rail(page, "Retention").click();
}

test.describe("#1707 W2.1 F1: an incremental set's wizard never talks about deleting the source", () => {
  test("the Retention step has no remote-source block and no tick, and says nothing is deleted from the source", async ({ page }) => {
    await toRetention(page, "kopia");
    await expect(page.getByText("Remote source handling")).toHaveCount(0);
    await expect(tick(page)).toHaveCount(0);
    await expect(page.getByTestId("retention-source-untouched")).toContainText("never deletes from its source");
    await expect(page.getByText(/free space on the server/)).toHaveCount(0);
  });

  test("the Retention step still shows the chain that prunes an incremental set's restore points", async ({ page }) => {
    await toRetention(page, "kopia");
    await expect(page.getByText("Inherited chain")).toBeVisible();
    await expect(page.getByText(/^(protected: never expired by any tier|not protected by the deployment's policy)$/)).toBeVisible();
    await expect(page.getByText(/a held snapshot is never\s+expired, by any tier/)).toBeVisible();
    await expect(page.getByTestId("retention-source-untouched")).toBeVisible();
  });

  test("Review is reachable without a tick, its Delete from source row says never, and the save goes through", async ({ page }) => {
    await toRetention(page, "kopia");
    await rail(page, "Review").click();
    await expect(page.getByText("yes, after a verified backup")).toHaveCount(0);
    await expect(page.getByText(/never, an incremental set only reads its source/i)).toBeVisible();
    await expect(page.getByRole("button", { name: /^Save & enable$/ })).toBeEnabled();
    await page.getByRole("button", { name: /^Save & enable$/ }).click();
    await expect(page).toHaveURL(/\/sets$/);
  });

  test("control: the artifact engine still asks for the tick and still says it deletes after a verified backup", async ({ page }) => {
    await toRetention(page, "artifact");
    await expect(tick(page)).toBeVisible();
    await expect(page.getByText(/whether retnd may free space on the server/)).toBeVisible();
    await tick(page).check();
    await rail(page, "Review").click();
    await expect(page.getByText("yes, after a verified backup")).toBeVisible();
  });

  test("the card of a set that has taken no restore point yet says so in restore points", async ({ page }) => {
    await toRetention(page, "kopia");
    await rail(page, "Review").click();
    await page.getByRole("button", { name: /^Save & enable$/ }).click();
    await expect(page).toHaveURL(/\/sets$/);
    const card = page.locator("article.card").filter({ hasText: "photos" });
    await expect(card).toContainText("no restore point has been taken for this backup set yet");
    await expect(card).not.toContainText(/artifact/i);
  });
});

test.describe("#1707 W2.1 F1: the restore of a snapshot says what is true", () => {
  test("after Start restore the operation never claims a remote artifact is removed", async ({ page }) => {
    await open(page, "/sets/production/postgres-primary/restore", "default");
    await page.getByRole("button", { name: "Continue" }).click();
    await page.getByRole("button", { name: "Continue" }).click();
    await page.getByLabel("Restore into").fill("/srv/restored");
    await page.getByRole("button", { name: "Continue" }).click();
    await page.getByRole("button", { name: "Start restore" }).click();
    await expect(page.getByText(/nothing is deleted from the source/i)).toBeVisible();
    await expect(page.getByText(/remote artifact/i)).toHaveCount(0);
    await expect(page.getByText("Cleaning remote source")).toHaveCount(0);
  });
});

test.describe("#1707 W2.1 F2: Save & enable says what it does", () => {
  test("its tooltip says the first run starts within seconds, and Save, enable & run says it asks for the run itself", async ({ page }) => {
    await toRetention(page, "artifact");
    await tick(page).check();
    await rail(page, "Review").click();
    await page.getByRole("button", { name: /^Save & enable$/ }).hover();
    const pop = page.locator(".tooltip__pop:visible");
    await expect(pop).toContainText(/first run/i);
    await expect(pop).not.toContainText("No backup starts now");
    await page.getByRole("button", { name: /Save, enable & run/ }).hover();
    await expect(page.locator(".tooltip__pop:visible")).toContainText(/immediately/i);
  });
});
