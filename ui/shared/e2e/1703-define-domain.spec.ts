import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";
import { open } from "./helpers";

const row = (page: Page, domain: string) => page.getByRole("row").filter({ has: page.getByText(domain, { exact: true }) });
const custody = (page: Page, domain: string) => row(page, domain).getByTestId("custody");
const generate = (page: Page) => page.getByRole("button", { name: "Generate one for me" });

async function declareGenerated(page: Page, id = "vault") {
  await page.getByLabel("Domain id", { exact: true }).fill(id);
  await generate(page).click();
  await page.getByRole("radio", { name: /^Isolated/ }).check();
  await page.getByRole("button", { name: "Create domain" }).click();
  await expect(page).toHaveURL(/\/repositories$/);
}

test.describe("#1703 Define a repository domain: a generated passphrase", () => {
  test("offers Generate one for me first, ahead of A file and An environment variable", async ({ page }) => {
    await open(page, "/repositories/new");
    await expect(page.getByTestId("passphrase-sources").getByRole("button")).toHaveText([
      "Generate one for me",
      "A file",
      "An environment variable"
    ]);
  });

  test("choosing it removes the reference boxes and says what happens in checkable words", async ({ page }) => {
    await open(page, "/repositories/new");
    await expect(page.getByLabel(/Passphrase file on this NAS/)).toBeVisible();
    await generate(page).click();
    await expect(page.getByLabel(/Passphrase file on this NAS/)).toHaveCount(0);
    await expect(page.getByLabel(/Passphrase environment variable/)).toHaveCount(0);
    const said = page.getByTestId("generate-explainer");
    await expect(said).toContainText("32 random bytes");
    await expect(said).toContainText("a file only the engine's account can read");
    await expect(said).toContainText("beside config.yaml");
    await expect(said).toContainText("never under the backup root");
    await expect(said).toContainText("never shown");
    await expect(said).toContainText("Degraded until the passphrase has been exported and the export confirmed");
  });

  test("shows the command that does the same", async ({ page }) => {
    await open(page, "/repositories/new");
    await page.getByLabel("Domain id", { exact: true }).fill("vault");
    await generate(page).click();
    await page.getByRole("radio", { name: /^Isolated/ }).check();
    await expect(page.getByText("retnd repository create vault --isolation isolated --generate-passphrase", { exact: true })).toBeVisible();
  });
});

test.describe("#1703 the isolation answer is required", () => {
  test("opens with neither choice ticked and Create disabled, with the reason as visible text", async ({ page }) => {
    await open(page, "/repositories/new");
    await expect(page.getByRole("radio", { name: /^Shared/ })).not.toBeChecked();
    await expect(page.getByRole("radio", { name: /^Isolated/ })).not.toBeChecked();
    await page.getByLabel("Domain id", { exact: true }).fill("vault");
    await generate(page).click();
    await expect(page.getByRole("button", { name: "Create domain" })).toBeDisabled();
    await expect(page.getByTestId("create-disabled-reason")).toContainText("Choose Shared or Isolated");
    await page.getByRole("radio", { name: /^Shared/ }).check();
    await expect(page.getByRole("button", { name: "Create domain" })).toBeEnabled();
    await expect(page.getByTestId("create-disabled-reason")).toHaveCount(0);
  });

  test("applies to a file reference as well, not only the generated passphrase", async ({ page }) => {
    await open(page, "/repositories/new");
    await page.getByLabel("Domain id", { exact: true }).fill("vault");
    await page.getByLabel(/Passphrase file on this NAS/).fill("/etc/retnd/vault.passphrase");
    await expect(page.getByRole("button", { name: "Create domain" })).toBeDisabled();
  });
});

test.describe("#1703 custody is a line on the domain's row", () => {
  test("a freshly generated domain reads Only on this machine, and says why it is Degraded", async ({ page }) => {
    await open(page, "/repositories/new");
    await declareGenerated(page);
    const line = custody(page, "vault");
    await expect(line).toHaveAttribute("data-state", "generated");
    await expect(line).toContainText("Only on this machine");
    await expect(line).toContainText("Degraded until");
    await expect(row(page, "vault").getByRole("button", { name: "Export\u2026" })).toBeVisible();
    await expect(row(page, "vault").getByRole("button", { name: /Confirm kept/ })).toHaveCount(0);
  });

  test("the four states are each a word, with the actions that follow the state", async ({ page }) => {
    await open(page, "/repositories", "custody-states");
    await expect(custody(page, "ref-domain")).toHaveAttribute("data-state", "reference");
    await expect(custody(page, "ref-domain")).toContainText("Yours to keep");
    await expect(custody(page, "gen-domain")).toContainText("Only on this machine");
    await expect(custody(page, "exp-domain")).toContainText("Exported, not confirmed");
    await expect(custody(page, "conf-domain")).toContainText("Confirmed kept");
    await expect(row(page, "ref-domain").getByRole("button", { name: /Export|Confirm/ })).toHaveCount(0);
    await expect(row(page, "gen-domain").getByRole("button", { name: "Export\u2026" })).toBeVisible();
    await expect(row(page, "exp-domain").getByRole("button", { name: "Confirm kept\u2026" })).toBeVisible();
    await expect(row(page, "exp-domain").getByRole("button", { name: "Export again\u2026" })).toBeVisible();
    await expect(row(page, "conf-domain").getByRole("button", { name: /Export|Confirm/ })).toHaveCount(0);
  });

  test("the row carries the state word and no date", async ({ page }) => {
    await open(page, "/repositories", "custody-states");
    await expect(custody(page, "exp-domain")).not.toContainText(/\d{4}-\d{2}-\d{2}/);
  });
});

test.describe("#1703 export is a file on the engine's machine, confirm is a second act", () => {
  test("asks for a path, says retnd cannot hand the file to a browser, and never shows the passphrase or the path as a link", async ({ page }) => {
    await open(page, "/repositories/new");
    await declareGenerated(page);
    await row(page, "vault").getByRole("button", { name: "Export\u2026" }).click();
    const d = page.getByRole("dialog", { name: "Export the passphrase of vault" });
    await d.getByLabel("Write the file to", { exact: true }).fill("/config/exports/vault.passphrase");
    await expect(d).toContainText("cannot hand the file to a browser");
    await expect(d).toContainText("copy it off this machine yourself");
    await expect(d.getByText("retnd repository passphrase export vault --to /config/exports/vault.passphrase", { exact: true })).toBeVisible();
    await d.getByRole("button", { name: "Export", exact: true }).click();
    await expect(d.getByTestId("export-step")).toHaveText("Step 2 of 2");
    await expect(d.getByRole("link")).toHaveCount(0);
    await expect(d).not.toContainText("/config/exports/vault.passphrase");
  });

  test("after the export the dialog moves to a statement: a tick, then Confirm it is kept", async ({ page }) => {
    await open(page, "/repositories/new");
    await declareGenerated(page);
    await row(page, "vault").getByRole("button", { name: "Export\u2026" }).click();
    const d = page.getByRole("dialog", { name: "Export the passphrase of vault" });
    await d.getByLabel("Write the file to", { exact: true }).fill("/config/exports/vault.passphrase");
    await d.getByRole("button", { name: "Export", exact: true }).click();
    const confirm = d.getByRole("button", { name: "Confirm it is kept" });
    await expect(confirm).toBeDisabled();
    await d.getByRole("checkbox", { name: /somewhere other than this machine/ }).check();
    await expect(confirm).toBeEnabled();
    await expect(d.getByText("retnd repository passphrase confirm-export vault", { exact: true })).toBeVisible();
    await confirm.click();
    await expect(custody(page, "vault")).toHaveAttribute("data-state", "confirmed");
    await expect(custody(page, "vault")).toContainText("Confirmed kept");
  });

  test("closing after step 1 leaves Confirm kept on the row", async ({ page }) => {
    await open(page, "/repositories/new");
    await declareGenerated(page);
    await row(page, "vault").getByRole("button", { name: "Export\u2026" }).click();
    const d = page.getByRole("dialog", { name: "Export the passphrase of vault" });
    await d.getByLabel("Write the file to", { exact: true }).fill("/config/exports/vault.passphrase");
    await d.getByRole("button", { name: "Export", exact: true }).click();
    await d.getByRole("button", { name: "Close" }).click();
    await expect(custody(page, "vault")).toHaveAttribute("data-state", "exported");
    await row(page, "vault").getByRole("button", { name: "Confirm kept\u2026" }).click();
    await expect(page.getByRole("dialog", { name: "Confirm the passphrase of vault is kept" })).toBeVisible();
  });

  test("where the gate opens for local accounts it asks for the account password", async ({ page }) => {
    await open(page, "/repositories/new", "local-account-profile");
    await declareGenerated(page);
    await row(page, "vault").getByRole("button", { name: "Export\u2026" }).click();
    const d = page.getByRole("dialog", { name: "Export the passphrase of vault" });
    await d.getByLabel("Write the file to", { exact: true }).fill("/config/exports/vault.passphrase");
    await expect(d.getByLabel("Your password")).toBeVisible();
    await expect(d.getByRole("button", { name: "Export", exact: true })).toBeDisabled();
    await d.getByLabel("Your password").fill("correct horse");
    await expect(d.getByRole("button", { name: "Export", exact: true })).toBeEnabled();
  });

  test("where the gate is shut it shows the gate notice with the command and no password box", async ({ page }) => {
    await open(page, "/repositories/new", "gate-shut");
    await declareGenerated(page);
    await row(page, "vault").getByRole("button", { name: "Export\u2026" }).click();
    const d = page.getByRole("dialog", { name: "Export the passphrase of vault" });
    await expect(d.locator("[data-gate-notice]")).toContainText("retnd repository passphrase export vault --to FILE");
    await expect(d.getByLabel("Your password")).toHaveCount(0);
    await expect(d.getByRole("button", { name: "Export", exact: true })).toBeDisabled();
  });
});
