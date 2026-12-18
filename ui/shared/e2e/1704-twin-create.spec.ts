import { expect, test } from "@playwright/test";
import { LOCAL, LOCAL_READ_ONLY, OLD, TWIN, applyWith, confirmCreate, confirmDialog, createTwin, planWith } from "./1704-twin-steps";

test.describe("#1704 the confirmation", () => {
  test("a set that is not read-only gets a destructive-style warning and an acknowledgement", async ({ page }) => {
    await planWith(page, LOCAL);
    await createTwin(page).click();
    const dialog = confirmDialog(page);
    await expect(dialog).toBeVisible();
    await expect(dialog.getByTestId("twin-confirm-warning")).toContainText(OLD + " keeps deleting each file it copies");
    await expect(dialog.getByTestId("twin-confirm-warning")).toContainText("backup-set read-only " + OLD + " on");
    await expect(confirmCreate(page)).toBeDisabled();
    await expect(confirmCreate(page)).toHaveClass(/btn--destructive(?!-)/);
    await dialog.getByRole("checkbox").check();
    await expect(confirmCreate(page)).toBeEnabled();
  });

  test("a read-only set gets a plain confirmation with no acknowledgement", async ({ page }) => {
    await planWith(page, LOCAL_READ_ONLY);
    await createTwin(page).click();
    const dialog = confirmDialog(page);
    await expect(dialog).toBeVisible();
    await expect(dialog.getByTestId("twin-confirm-warning")).toHaveCount(0);
    await expect(dialog.getByRole("checkbox")).toHaveCount(0);
    await expect(confirmCreate(page)).toBeEnabled();
    await expect(confirmCreate(page)).not.toHaveClass(/btn--destructive(?!-)/);
  });

  test("the dialog names the twin, the domain and the command, and says the old set is not touched", async ({ page }) => {
    await planWith(page, LOCAL_READ_ONLY);
    await createTwin(page).click();
    const dialog = confirmDialog(page);
    await expect(dialog).toContainText(TWIN);
    await expect(dialog).toContainText("primary-nas");
    await expect(dialog).toContainText(OLD + " is not touched");
    await expect(
      dialog.getByText("retnd backup-set twin production/auth-config --repository-domain primary-nas --apply", { exact: true })
    ).toBeVisible();
  });

  test("Cancel writes nothing and leaves the plan up", async ({ page }) => {
    await planWith(page, LOCAL_READ_ONLY);
    await createTwin(page).click();
    await confirmDialog(page).getByRole("button", { name: "Cancel" }).click();
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(page.getByTestId("twin-plan")).toBeVisible();
    await expect(page.getByTestId("twin-result")).toHaveCount(0);
  });
});

test.describe("#1704 the result", () => {
  test("names the twin, links to it, shows its uuid and says the old set was not touched", async ({ page }) => {
    await applyWith(page, LOCAL_READ_ONLY);
    const result = page.getByTestId("twin-result");
    await expect(result).toContainText("Created " + TWIN);
    await expect(result.getByRole("link", { name: TWIN })).toHaveAttribute("href", "/sets/production/auth-config-incremental");
    await expect(result.getByTestId("twin-uuid")).toHaveText(/^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/);
    await expect(result).toContainText(OLD + " was not touched");
    await expect(result.getByRole("link", { name: "Open " + OLD })).toHaveAttribute("href", "/sets/production/auth-config");
  });

  test("the plan and the create button are gone once the twin exists", async ({ page }) => {
    await applyWith(page, LOCAL);
    await expect(page.getByTestId("twin-plan")).toHaveCount(0);
    await expect(createTwin(page)).toHaveCount(0);
  });

  test("the link opens the twin's own page, which is an incremental set", async ({ page }) => {
    await applyWith(page, LOCAL_READ_ONLY);
    await page.getByTestId("twin-result").getByRole("link", { name: TWIN }).click();
    await expect(page).toHaveURL(/\/sets\/production\/auth-config-incremental$/);
    await expect(page.getByRole("button", { name: "Snapshots" })).toBeVisible();
  });

  test("the result shows the retire advice and its command", async ({ page }) => {
    await applyWith(page, LOCAL_READ_ONLY);
    await expect(page.getByTestId("twin-result")).toContainText("run both until you trust the twin");
  });
});
