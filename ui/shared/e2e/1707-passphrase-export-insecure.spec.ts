import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";
import { open, setTheme } from "./helpers";

const PASSWORD = "correct-horse-battery";
const ASK = "This connection is not encrypted";
const row = (page: Page, domain: string) => page.getByRole("row").filter({ has: page.getByText(domain, { exact: true }) });
const exportDialog = (page: Page) => page.getByRole("dialog", { name: "Export the passphrase of vault" });
const ask = (page: Page) => page.getByRole("dialog", { name: ASK });

async function declareVault(page: Page, scenario: string) {
  await open(page, "/repositories/new", scenario);
  await page.getByLabel("Domain id", { exact: true }).fill("vault");
  await page.getByRole("button", { name: "Generate one for me" }).click();
  await page.getByRole("radio", { name: /^Isolated/ }).check();
  await page.getByRole("button", { name: "Create domain" }).click();
  await expect(page).toHaveURL(/\/repositories$/);
}

async function fillExport(page: Page) {
  await row(page, "vault").getByRole("button", { name: "Export\u2026" }).click();
  const d = exportDialog(page);
  await d.getByLabel("Write the file to", { exact: true }).fill("/config/exports/vault.passphrase");
  await d.getByLabel("Your password").fill(PASSWORD);
  return d;
}

test.describe("#1707 exporting the passphrase over a connection that is not encrypted", () => {
  test("the first press asks, with no other gated act answered before it, and a yes exports", async ({ page }) => {
    await declareVault(page, "insecure-transport");
    const d = await fillExport(page);
    await d.getByRole("button", { name: "Export", exact: true }).click();
    await expect(ask(page)).toBeVisible();
    await expect(ask(page)).toContainText(/password/i);
    await ask(page).getByRole("button", { name: "Continue anyway" }).click();
    await expect(d.getByTestId("export-step")).toHaveText("Step 2 of 2");
    await expect(d).not.toContainText("Nothing was sent");
    await expect(row(page, "vault").getByTestId("custody")).toHaveAttribute("data-state", "exported");
  });

  test("a no sends nothing, says so, and pressing Export again asks again", async ({ page }) => {
    await declareVault(page, "insecure-transport");
    const d = await fillExport(page);
    await d.getByRole("button", { name: "Export", exact: true }).click();
    await ask(page).getByRole("button", { name: "Cancel" }).click();
    await expect(ask(page)).toHaveCount(0);
    await expect(d.getByRole("alert")).toContainText("Nothing was sent");
    await expect(d.getByTestId("export-step")).toHaveCount(0);
    await expect(row(page, "vault").getByTestId("custody")).toHaveAttribute("data-state", "generated");
    await d.getByLabel("Your password").fill(PASSWORD);
    await d.getByRole("button", { name: "Export", exact: true }).click();
    await expect(ask(page)).toBeVisible();
    await ask(page).getByRole("button", { name: "Continue anyway" }).click();
    await expect(d.getByTestId("export-step")).toHaveText("Step 2 of 2");
  });

  test("Escape on the question is a no too: the export dialog stays on step 1 and says nothing was sent", async ({ page }) => {
    await declareVault(page, "insecure-transport");
    const d = await fillExport(page);
    await d.getByRole("button", { name: "Export", exact: true }).click();
    await expect(ask(page)).toBeVisible();
    await page.keyboard.press("Escape");
    await expect(ask(page)).toHaveCount(0);
    await expect(d).toBeVisible();
    await expect(d.getByRole("alert")).toContainText("Nothing was sent");
    await expect(d.getByTestId("export-step")).toHaveCount(0);
    await expect(row(page, "vault").getByTestId("custody")).toHaveAttribute("data-state", "generated");
  });

  test("a yes given once holds: a second export in the same page is not asked again", async ({ page }) => {
    await declareVault(page, "insecure-transport");
    const d = await fillExport(page);
    await d.getByRole("button", { name: "Export", exact: true }).click();
    await ask(page).getByRole("button", { name: "Continue anyway" }).click();
    await expect(d.getByTestId("export-step")).toHaveText("Step 2 of 2");
    await d.getByRole("button", { name: "Close" }).click();
    await row(page, "vault").getByRole("button", { name: "Export again\u2026" }).click();
    const again = exportDialog(page);
    await again.getByLabel("Write the file to", { exact: true }).fill("/config/exports/vault-2.passphrase");
    await again.getByLabel("Your password").fill(PASSWORD);
    await again.getByRole("button", { name: "Export", exact: true }).click();
    await expect(again.getByTestId("export-step")).toHaveText("Step 2 of 2");
    await expect(ask(page)).toHaveCount(0);
  });

  test("the question is readable in both themes", async ({ page }) => {
    await declareVault(page, "insecure-transport");
    const d = await fillExport(page);
    await d.getByRole("button", { name: "Export", exact: true }).click();
    await expect(ask(page)).toBeVisible();
    for (const theme of ["light", "dark"] as const) {
      await setTheme(page, theme);
      await expect(page.locator("html")).toHaveAttribute("data-theme", theme);
      await expect(ask(page)).toBeVisible();
    }
  });

  test("control: on an encrypted or same-machine connection the export is never asked", async ({ page }) => {
    await declareVault(page, "local-account-profile");
    const d = await fillExport(page);
    await d.getByRole("button", { name: "Export", exact: true }).click();
    await expect(d.getByTestId("export-step")).toHaveText("Step 2 of 2");
    await expect(ask(page)).toHaveCount(0);
  });
});
