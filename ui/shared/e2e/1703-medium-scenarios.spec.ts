import { expect, test } from "@playwright/test";
import type { Locator, Page } from "@playwright/test";
import { open } from "./helpers";

const medium = (page: Page) => page.getByLabel("Stored in", { exact: true });

async function openForm(page: Page, scenario = "default") {
  await open(page, "/repositories/new", scenario);
  await expect(page.getByRole("heading", { name: "Define a repository domain" })).toBeVisible();
}

async function fillRequired(page: Page, id = "vault") {
  await page.getByLabel("Domain id", { exact: true }).fill(id);
  await page.getByRole("button", { name: "Generate one for me" }).click();
  await page.getByRole("radio", { name: /^Isolated/ }).check();
}

const echo = (page: Page, line: string) => page.getByText(line, { exact: true });

const declare = (page: Page) => page.getByRole("button", { name: "Create domain" }).click();

const optionValues = (select: Locator) =>
  select.locator("option").evaluateAll((options) => options.map((o) => (o as HTMLOptionElement).value));

test.describe("#1703 the storage medium when the deployment has none, or refuses the one chosen", () => {
  test("no s3 medium declared: the select offers only This machine, is disabled, and says where to declare one", async ({ page }) => {
    await openForm(page, "medium-none");
    const select = medium(page);
    await expect(page.getByTestId("medium-none")).toBeVisible();
    expect(await optionValues(select)).toEqual([""]);
    await expect(select).toBeDisabled();
    await expect(page.getByTestId("medium-none")).toContainText("No s3 storage medium is declared");
    await expect(page.getByTestId("medium-none").getByRole("link", { name: /storage destinations/i })).toBeVisible();
    await fillRequired(page);
    await expect(echo(page, "retnd repository create vault --isolation isolated --generate-passphrase")).toBeVisible();
    await declare(page);
    await expect(page).toHaveURL(/\/repositories$/);
  });

  test("a medium declared in the list but refused on create: the refusal is shown, nothing is written, the choice stays", async ({ page }) => {
    await openForm(page, "medium-refused");
    await fillRequired(page);
    await medium(page).selectOption("offsite_s3");
    await declare(page);
    const refusal = page.getByText("This deployment refused the declaration");
    await expect(refusal).toBeVisible();
    await expect(page.getByText(/medium "offsite_s3" is not declared in storage_mediums/)).toBeVisible();
    await expect(page).toHaveURL(/\/repositories\/new(\?|$)/);
    await expect(medium(page)).toHaveValue("offsite_s3");
    await expect(page.getByLabel("Domain id", { exact: true })).toHaveValue("vault");
  });

  test("the storage medium read failing leaves This machine usable and says the read failed", async ({ page }) => {
    await openForm(page, "medium-read-fails");
    await expect(medium(page)).toBeDisabled();
    await expect(page.getByTestId("medium-none")).toContainText("could not be read");
    await fillRequired(page);
    await declare(page);
    await expect(page).toHaveURL(/\/repositories$/);
  });
});
