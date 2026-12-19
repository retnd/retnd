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

test.describe("#1703 Define a repository domain: the storage medium", () => {
  test("lists the declared s3 mediums and nothing else, with This machine first", async ({ page }) => {
    await openForm(page);
    const select = medium(page);
    await expect(select).toBeVisible();
    await expect(select.locator("option")).toHaveCount(3);
    expect(await optionValues(select)).toEqual(["", "offsite_s3", "offsite_cold"]);
    await expect(select.locator("option").first()).toHaveText(/^This machine/);
    await expect(select.locator("option", { hasText: "offsite_s3" })).toContainText("nas-backups");
    await expect(select.locator("option", { hasText: "usb_shelf" })).toHaveCount(0);
  });

  test("opens with no medium selected, and the terminal line carries no --medium", async ({ page }) => {
    await openForm(page);
    await expect(medium(page)).toHaveValue("");
    await fillRequired(page);
    await expect(echo(page, "retnd repository create vault --isolation isolated --generate-passphrase")).toBeVisible();
  });

  test("choosing a medium adds --medium to the terminal line and choosing This machine takes it away", async ({ page }) => {
    await openForm(page);
    await fillRequired(page);
    await medium(page).selectOption("offsite_s3");
    await expect(echo(page, "retnd repository create vault --isolation isolated --medium offsite_s3 --generate-passphrase")).toBeVisible();
    await medium(page).selectOption("");
    await expect(echo(page, "retnd repository create vault --isolation isolated --generate-passphrase")).toBeVisible();
  });

  test("a medium and a location are one or the other: choosing a medium locks and empties the location", async ({ page }) => {
    await openForm(page);
    await fillRequired(page);
    const location = page.getByLabel("Storage location", { exact: true });
    await location.fill("/data/backups");
    await expect(echo(page, "retnd repository create vault --isolation isolated --location /data/backups --generate-passphrase")).toBeVisible();
    await medium(page).selectOption("offsite_s3");
    await expect(location).toBeDisabled();
    await expect(location).toHaveValue("");
    await expect(echo(page, "retnd repository create vault --isolation isolated --medium offsite_s3 --generate-passphrase")).toBeVisible();
    await medium(page).selectOption("");
    await expect(location).toBeEnabled();
  });

  test("declaring on a medium names the bucket's medium in what the fleet page says about the domain", async ({ page }) => {
    await openForm(page);
    await fillRequired(page);
    await medium(page).selectOption("offsite_cold");
    await declare(page);
    await expect(page).toHaveURL(/\/repositories$/);
    await expect(page.getByText(/stored in the bucket of storage medium offsite_cold/)).toBeVisible();
    await expect(page.getByText(/fixed once the domain holds a snapshot/)).toBeVisible();
  });

  test("declaring on this machine says nothing about a medium", async ({ page }) => {
    await openForm(page);
    await fillRequired(page);
    await declare(page);
    await expect(page).toHaveURL(/\/repositories$/);
    await expect(page.getByText(/stored in the bucket of storage medium/)).toHaveCount(0);
  });
});
