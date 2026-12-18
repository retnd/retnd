import { expect, test } from "@playwright/test";
import type { Page } from "@playwright/test";
import { open } from "./helpers";

const PASSWORD = "correct-horse-battery";
const DESTINATION = "/config/exports/vault.passphrase";

async function trace(page: Page, logs: string[]) {
  const dom = await page.evaluate(() => {
    const parts = [document.documentElement.outerHTML];
    for (const el of Array.from(document.querySelectorAll("input, textarea")))
      parts.push((el as HTMLInputElement).value);
    for (const el of Array.from(document.querySelectorAll("*")))
      for (const name of el.getAttributeNames()) parts.push(name + "=" + (el.getAttribute(name) ?? ""));
    return parts.join("\n");
  });
  const storage = await page.evaluate(() => {
    const dump = (s: Storage) => Array.from({ length: s.length }, (_, i) => s.key(i) + "=" + s.getItem(s.key(i) ?? ""));
    return [...dump(window.localStorage), ...dump(window.sessionStorage)].join("\n");
  });
  return { dom, storage, url: page.url(), logs: logs.join("\n") };
}

async function expectNowhere(page: Page, logs: string[], secret: string) {
  const seen = await trace(page, logs);
  expect(seen.dom.includes(secret), "in the DOM, an input value or an attribute").toBe(false);
  expect(seen.storage.includes(secret), "in localStorage or sessionStorage").toBe(false);
  expect(seen.url.includes(secret), "in the URL").toBe(false);
  expect(seen.logs.includes(secret), "in the console").toBe(false);
}

test.describe("#1703 the export step leaves no secret behind", () => {
  test("after the export, the account password is nowhere on the page, in storage, the URL or the console", async ({ page }) => {
    const logs: string[] = [];
    page.on("console", (m) => logs.push(m.type() + " " + m.text()));
    page.on("pageerror", (e) => logs.push("pageerror " + e.message));
    await open(page, "/repositories/new", "local-account-profile");
    await page.getByLabel("Domain id", { exact: true }).fill("vault");
    await page.getByRole("button", { name: "Generate one for me" }).click();
    await page.getByRole("radio", { name: /^Isolated/ }).check();
    await page.getByRole("button", { name: "Create domain" }).click();
    await expect(page).toHaveURL(/\/repositories$/);
    await expectNowhere(page, logs, PASSWORD);

    const row = page.getByRole("row").filter({ has: page.getByText("vault", { exact: true }) });
    await row.getByRole("button", { name: "Export\u2026" }).click();
    const d = page.getByRole("dialog");
    await d.getByLabel("Write the file to", { exact: true }).fill(DESTINATION);
    await d.getByLabel("Your password").fill(PASSWORD);
    await d.getByRole("button", { name: "Export", exact: true }).click();
    await expect(d.getByTestId("export-step")).toHaveText("Step 2 of 2");
    await expect(d.getByLabel("Your password")).toHaveCount(0);
    await expectNowhere(page, logs, PASSWORD);
    await expect(page.locator('a[href*="vault.passphrase"]')).toHaveCount(0);

    await d.getByRole("checkbox").check();
    await d.getByRole("button", { name: "Confirm it is kept" }).click();
    await expect(page.getByRole("dialog")).toHaveCount(0);
    await expect(row.getByTestId("custody")).toHaveAttribute("data-state", "confirmed");
    await expectNowhere(page, logs, PASSWORD);
    await expect(page.locator('a[href*="vault.passphrase"]')).toHaveCount(0);
  });

});
