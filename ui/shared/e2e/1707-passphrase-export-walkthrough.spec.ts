import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";
import { open, preselectTheme, setTheme } from "./helpers";

const beat = async (p: Page, ms = 1300) => {
  await p.mouse.move(1270, 5);
  await p.waitForTimeout(ms);
};

test.use({ viewport: { width: 1280, height: 900 }, video: process.env.E2E_VIDEO ? { mode: "on", size: { width: 1280, height: 900 } } : "off" });

for (const theme of ["light", "dark"] as const) {
  test(`1707 walkthrough (${theme}): exporting a passphrase over plain HTTP asks first`, async ({ page }) => {
    test.setTimeout(180_000);
    await preselectTheme(page, theme);
    await open(page, "/repositories/new", "insecure-transport");
    await setTheme(page, theme);
    await page.getByLabel("Domain id", { exact: true }).fill("vault");
    await page.getByRole("button", { name: "Generate one for me" }).click();
    await page.getByRole("radio", { name: /^Isolated/ }).check();
    await beat(page, 1400);
    await page.getByRole("button", { name: "Create domain" }).click();
    await expect(page).toHaveURL(/\/repositories$/);
    await setTheme(page, theme);
    await beat(page, 1400);

    const row = page.getByRole("row").filter({ has: page.getByText("vault", { exact: true }) });
    await row.getByRole("button", { name: "Export\u2026" }).click();
    const dialog = page.getByRole("dialog", { name: "Export the passphrase of vault" });
    await dialog.getByLabel("Write the file to", { exact: true }).fill("/config/exports/vault.passphrase");
    await dialog.getByLabel("Your password").fill("correct-horse-battery");
    await beat(page, 1600);

    await dialog.getByRole("button", { name: "Export", exact: true }).click();
    const ask = page.getByRole("dialog", { name: "This connection is not encrypted" });
    await expect(ask).toBeVisible();
    await beat(page, 2600);

    await ask.getByRole("button", { name: "Continue anyway" }).click();
    await expect(dialog.getByTestId("export-step")).toHaveText("Step 2 of 2");
    await expect(dialog).not.toContainText("Nothing was sent");
    await beat(page, 2600);
  });
}
