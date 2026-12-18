import { expect } from "@playwright/test";
import type { Page } from "@playwright/test";

export const KEY = "FAKE-TEST-KEY-MATERIAL-not-a-real-key-0123456789";

export const rail = (page: Page, name: string) => page.locator('button[data-complete][aria-label="' + name + '"]');
export const kind = (page: Page, which: "ssh" | "local") =>
  page.getByRole("radio", { name: which === "ssh" ? /Another machine over SSH/ : /A directory on this machine/ });
export const engineChoice = (page: Page, which: "artifact" | "kopia") =>
  page.getByRole("radio", { name: which === "artifact" ? /Artifact/ : /Incremental/ });

export async function proveSshSource(page: Page) {
  await rail(page, "Connection test").click();
  await page.getByRole("radio", { name: /Import key/ }).check();
  await page.getByLabel(/private key/i).fill(KEY);
  await page.getByRole("button", { name: "Import key", exact: true }).click();
  await expect(page.getByText(/key imported/i)).toBeVisible();
  await expect(page.getByRole("button", { name: "Trust host" })).toBeEnabled();
  await page.getByRole("button", { name: "Trust host" }).click();
  await page.getByRole("button", { name: /^Test connection$/ }).click();
  await expect(page.getByText(/This source has been proven/i)).toBeVisible();
}

export async function chooseLocalDirectory(page: Page, name = "photos", folder = "/srv/photos") {
  await kind(page, "local").check();
  await page.getByLabel("Backup set name").fill(name);
  await page.getByLabel("Directory to back up").fill(folder);
}
