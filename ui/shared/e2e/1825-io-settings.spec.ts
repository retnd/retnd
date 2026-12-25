import { expect, test } from "@playwright/test";
import { open } from "./helpers";

const SETTINGS = "/settings";
const SET = "/sets/production/postgres-primary";
const card = (page: import("@playwright/test").Page) => page.getByRole("region", { name: "Assurance" }).first();

test.describe("#1825 priority, read rate and budget on Settings", () => {
  test("the cost of both modes is on screen before anything is saved, and it follows the choice", async ({ page }) => {
    await open(page, SETTINGS);
    const cost = card(page).getByTestId("read-cost");
    await expect(cost.getByTestId("cost-drive_life")).toHaveAttribute("data-selected", "true");
    await expect(cost.getByTestId("cost-integrity")).toContainText(/TB a day/);
    await expect(cost.getByTestId("cost-integrity")).toContainText(/1h 39m/);
    await card(page).getByRole("combobox", { name: "Priority" }).selectOption("integrity");
    await expect(cost.getByTestId("cost-integrity")).toHaveAttribute("data-selected", "true");
    await expect(cost.getByTestId("cost-drive_life")).toHaveAttribute("data-selected", "false");
    await expect(card(page).getByText("Saved")).toHaveCount(0);
  });

  test("a hard disk gets its share of the yearly workload and no years left", async ({ page }) => {
    await open(page, SETTINGS);
    const cost = card(page).getByTestId("read-cost");
    await expect(cost.getByTestId("cost-share-integrity")).toContainText(/times the 180 TB a year/);
    await expect(cost).not.toContainText(/years? (left|remaining)/i);
  });

  test("an SSD is told what costs it, and reading is not it", async ({ page }) => {
    await open(page, SETTINGS, "io-ssd");
    const cost = card(page).getByTestId("read-cost");
    await expect(cost).toContainText(/writes/i);
    await expect(cost.getByTestId("cost-share-integrity")).toHaveCount(0);
    expect(await cost.innerText()).not.toMatch(/(reads?|reading)[^.]*wear/i);
  });

  test("saving integrity sticks and leaves nothing pending", async ({ page }) => {
    await open(page, SETTINGS);
    await card(page).getByRole("combobox", { name: "Priority" }).selectOption("integrity");
    await card(page).getByRole("button", { name: "Save", exact: true }).click();
    await expect(card(page).getByRole("status")).toHaveText("Saved");
    await expect(card(page).getByRole("combobox", { name: "Priority" })).toHaveValue("integrity");
    await expect(card(page).getByRole("button", { name: "Save", exact: true })).toBeDisabled();
  });

  test("a saved budget too small for the cadence is warned about", async ({ page }) => {
    await open(page, SETTINGS, "io-budget-short");
    await expect(card(page).getByTestId("coverage-warning")).toContainText(/7d/);
  });

  test("a set's own policy chooses its priority and sees its own cost, and the rate and budget stay deployment-wide", async ({ page }) => {
    await open(page, SET);
    const section = card(page);
    await section.getByRole("radio", { name: "This set's own policy" }).check();
    await section.getByRole("combobox", { name: "Priority" }).selectOption("integrity");
    await expect(section.getByTestId("read-cost")).toBeVisible();
    await expect(section.getByTestId("cost-integrity")).toHaveAttribute("data-selected", "true");
    await expect(section.getByRole("textbox", { name: "Read rate limit" })).toHaveCount(0);
    await expect(section.getByRole("textbox", { name: "Daily read budget" })).toHaveCount(0);
    await expect(section.locator('[data-testid="host-knob"]', { hasText: "Daily read budget" })).toContainText("Deployment-wide");
  });
});
