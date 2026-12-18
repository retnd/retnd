import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";
import { open } from "./helpers";

const SET = "/sets/production/postgres-primary/snapshot-retention";
const apply = (page: Page) => page.getByRole("button", { name: /^Apply plan/ });
const dialog = (page: Page) => page.getByRole("dialog", { name: /^Delete 1 snapshot of production\/postgres-primary/ });
const STORAGE = "Storage comes back later: maintenance reclaims it over several daily windows";

test.describe("#1703 the plan is on the page", () => {
  test("shows the plan, when it expires, and how many it deletes, keeps and refuses", async ({ page }) => {
    await open(page, SET);
    const card = page.getByTestId("retention-plan");
    await expect(card).toBeVisible();
    await expect(card.getByTestId("plan-id")).toContainText("snapplan_");
    await expect(card.getByTestId("plan-expires")).toContainText("Expires");
    await expect(card.getByTestId("plan-deletes")).toHaveText("1 to delete");
    await expect(card.getByTestId("plan-keeps")).toContainText("keep");
    await expect(card.getByTestId("plan-refuses")).toContainText("refused");
  });

  test("the header says nothing here has run, and the old pass sentence is gone", async ({ page }) => {
    await open(page, SET);
    await expect(page.getByText(/nothing here has run/)).toBeVisible();
    await expect(page.getByText(/nothing is removed until the deployment's own pass runs/)).toHaveCount(0);
    await expect(page.getByText(/nothing is removed until somebody applies a plan/i)).toBeVisible();
  });

  test("Apply plan is outlined in the danger colour and enabled when the plan deletes something", async ({ page }) => {
    await open(page, SET);
    await expect(apply(page)).toBeEnabled();
    await expect(apply(page)).toHaveClass(/btn--destructive(?!-)/);
  });

  test("a plan that deletes nothing disables it and says why as visible text", async ({ page }) => {
    await open(page, SET, "retention-apply-nothing");
    await expect(apply(page)).toBeDisabled();
    await expect(page.getByTestId("apply-disabled-reason")).toHaveText("This plan deletes nothing");
  });

  test("an expired plan disables it and says to preview again", async ({ page }) => {
    await open(page, SET, "retention-apply-expired");
    await expect(apply(page)).toBeDisabled();
    await expect(page.getByTestId("apply-disabled-reason")).toHaveText("This plan has expired, preview again");
  });
});

test.describe("#1703 the confirmation names what goes", () => {
  test("lists every snapshot the plan deletes, how many stay, the storage sentence and the command", async ({ page }) => {
    await open(page, SET);
    await apply(page).click();
    const d = dialog(page);
    await expect(d).toBeVisible();
    await expect(d.getByTestId("apply-delete-list").getByRole("listitem")).toHaveCount(1);
    await expect(d.getByTestId("apply-delete-list")).toContainText("5fa2091db7c3e864");
    await expect(d).toContainText("stay");
    await expect(d).toContainText("A refused snapshot is not touched");
    await expect(d).toContainText(STORAGE);
    await expect(d.getByRole("link", { name: "maintenance" })).toHaveAttribute("href", /\/repositories\/maintenance$/);
    await expect(d.getByText("retnd snapshot retention apply production/postgres-primary --acknowledge")).toBeVisible();
  });

  test("the confirm button stays disabled until the acknowledgement is ticked", async ({ page }) => {
    await open(page, SET);
    await apply(page).click();
    const confirm = dialog(page).getByRole("button", { name: "Apply plan", exact: true });
    await expect(confirm).toBeDisabled();
    await dialog(page).getByRole("checkbox").check();
    await expect(confirm).toBeEnabled();
  });

  test("confirming applies the plan, names it, the count and the operation, and re-reads the table", async ({ page }) => {
    await open(page, SET);
    await expect(page.getByRole("cell", { name: "Delete", exact: true })).toHaveCount(1);
    await apply(page).click();
    await dialog(page).getByRole("checkbox").check();
    await dialog(page).getByRole("button", { name: "Apply plan", exact: true }).click();
    const done = page.getByTestId("apply-result");
    await expect(done).toContainText("1 snapshot deleted");
    await expect(done).toContainText("snapplan_");
    await expect(done.getByRole("link", { name: /op_/ })).toHaveAttribute("href", /\/activity/);
    await expect(done).toContainText(STORAGE);
    await expect(page.getByRole("cell", { name: "Delete", exact: true })).toHaveCount(0);
    await expect(apply(page)).toBeDisabled();
  });
});

test.describe("#1703 a stale plan is a refusal, not an error", () => {
  test("keeps the list, offers Preview again, says nothing was deleted and what moved", async ({ page }) => {
    await open(page, SET, "retention-apply-stale");
    await apply(page).click();
    await dialog(page).getByRole("checkbox").check();
    await dialog(page).getByRole("button", { name: "Apply plan", exact: true }).click();
    const d = dialog(page);
    await expect(d.getByTestId("apply-stale")).toContainText("Nothing was deleted");
    await expect(d.getByTestId("apply-stale")).toContainText("the snapshots, a hold, the selection, the configuration or the clock");
    await expect(d.getByTestId("apply-delete-list").getByRole("listitem")).toHaveCount(1);
    await expect(d.getByRole("button", { name: "Apply plan", exact: true })).toHaveCount(0);
    await expect(d.getByRole("button", { name: "Preview again" })).toBeVisible();
    await expect(page.getByTestId("apply-result")).toHaveCount(0);
  });

  test("a busy apply reads the same way with its own sentence", async ({ page }) => {
    await open(page, SET, "retention-apply-busy");
    await apply(page).click();
    await dialog(page).getByRole("checkbox").check();
    await dialog(page).getByRole("button", { name: "Apply plan", exact: true }).click();
    await expect(dialog(page).getByTestId("apply-busy")).toContainText("Another apply is running for this set");
    await expect(dialog(page).getByTestId("apply-busy")).toContainText("Nothing was deleted");
  });
});

test.describe("#1703 the gate", () => {
  test("a shut gate disables the button before anybody presses it and names the command", async ({ page }) => {
    await open(page, SET, "gate-shut");
    const notice = page.locator("[data-gate-notice]");
    await expect(notice).toBeVisible();
    await expect(notice).toContainText("retnd snapshot retention apply production/postgres-primary --acknowledge");
    await expect(apply(page)).toBeDisabled();
  });

  test("an open gate on an unencrypted connection asks for the existing acknowledgement before it applies", async ({ page }) => {
    await open(page, SET, "insecure-transport");
    await apply(page).click();
    await dialog(page).getByRole("checkbox").check();
    await dialog(page).getByRole("button", { name: "Apply plan", exact: true }).click();
    const ask = page.getByRole("dialog", { name: "This connection is not encrypted" });
    await expect(ask).toBeVisible();
    await expect(page.getByTestId("apply-result")).toHaveCount(0);
    await ask.getByRole("button", { name: "Continue anyway" }).click();
    await expect(page.getByTestId("apply-result")).toContainText("1 snapshot deleted");
  });
});

test.describe("#1703 a plan id is never sent again after its answer", () => {
  test("Apply plan is disabled while the apply is pending", async ({ page }) => {
    await open(page, SET, "insecure-transport");
    await apply(page).click();
    await dialog(page).getByRole("checkbox").check();
    await dialog(page).getByRole("button", { name: "Apply plan", exact: true }).click();
    await expect(page.getByRole("dialog", { name: "This connection is not encrypted" })).toBeVisible();
    await expect(apply(page)).toBeDisabled();
  });

  test("a stale plan closed with Cancel cannot be applied again until it is previewed again", async ({ page }) => {
    await open(page, SET, "retention-apply-stale");
    const refused = await page.getByTestId("plan-id").textContent();
    await apply(page).click();
    await dialog(page).getByRole("checkbox").check();
    await dialog(page).getByRole("button", { name: "Apply plan", exact: true }).click();
    await expect(dialog(page).getByTestId("apply-stale")).toBeVisible();
    await dialog(page).getByRole("button", { name: "Cancel" }).click();
    await expect(apply(page)).toBeDisabled();
    await expect(page.getByTestId("apply-disabled-reason")).toHaveText("This plan was refused, preview again");
    await page.getByRole("button", { name: "Preview again" }).click();
    await expect(page.getByTestId("plan-id")).not.toHaveText(refused ?? "");
    await expect(apply(page)).toBeEnabled();
  });

  test("a busy refusal closed with Escape cannot be applied again until it is previewed again", async ({ page }) => {
    await open(page, SET, "retention-apply-busy");
    await apply(page).click();
    await dialog(page).getByRole("checkbox").check();
    await dialog(page).getByRole("button", { name: "Apply plan", exact: true }).click();
    await expect(dialog(page).getByTestId("apply-busy")).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(apply(page)).toBeDisabled();
    await expect(page.getByTestId("apply-disabled-reason")).toHaveText("This plan was refused, preview again");
  });
});
