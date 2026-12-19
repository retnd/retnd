import { expect } from "@playwright/test";
import type { Page } from "@playwright/test";
import { open } from "./helpers";
import { chooseLocalDirectory, engineChoice, rail } from "./1703-wizard-steps";

export const isolation = (page: Page, which: "isolated" | "shared") =>
  page.getByRole("radiogroup", { name: "Isolation" }).getByRole("radio", { name: which === "isolated" ? /^Isolated/ : /^Shared/ });
export const passphrase = (page: Page, which: "generate" | "file" | "env") =>
  page
    .getByRole("radiogroup", { name: "Passphrase" })
    .getByRole("radio", {
      name: which === "generate" ? /^Generate one for me/ : which === "file" ? /^A file on this machine/ : /^An environment variable/
    });
export const location = (page: Page) => page.getByLabel("Where the repository is stored");
export const domainId = (page: Page) => page.getByLabel("New domain id");
export const echo = (page: Page) => page.getByText(/^retnd backup-set create /);

export async function toDomainStep(page: Page, scenario = "first-run", path = "/sets/new") {
  await open(page, path, scenario);
  await chooseLocalDirectory(page, "photos", "/srv/photos");
  await rail(page, "Connection test").click();
  await rail(page, "Engine").click();
  await engineChoice(page, "kopia").check();
  await rail(page, "Repository").click();
}

export async function declareHome(page: Page, where = "/data/backups") {
  await domainId(page).fill("home");
  await location(page).fill(where);
}

export async function toReview(page: Page) {
  await rail(page, "Retention").click();
  await page.getByRole("checkbox", { name: /remote backup will be removed only after/i }).check();
  await rail(page, "Review").click();
  await expect(page.getByTestId("review-domain")).toBeVisible();
}

export const finish = (page: Page) => page.getByRole("button", { name: "Finish setup" });
export const refusal = (page: Page) => page.getByTestId("declaration-refusal");
