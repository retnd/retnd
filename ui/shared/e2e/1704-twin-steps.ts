import { expect } from "@playwright/test";
import type { Page } from "@playwright/test";
import { open } from "./helpers";

export const OLD = "production/auth-config";
export const TWIN = "production/auth-config-incremental";
export const LOCAL = "twin-local";
export const LOCAL_READ_ONLY = "twin-local-read-only";
export const DOMAIN = "primary-nas";

export const SFTP_SENTENCE =
  'service: a twin needs a source the incremental engine can walk: backend: this backend cannot list a directory in bounded memory: "sftp". Back this source up from an explicit path list instead. Mount the tree on this machine (NFS, SMB or a bind mount into the container) and point a new set at the mount, or keep the artifact engine, which is the right engine for a source reached over SSH';

export const showPlan = (page: Page) => page.getByRole("button", { name: "Show plan", exact: true });
export const createTwin = (page: Page) => page.getByRole("button", { name: "Create twin", exact: true });
export const confirmDialog = (page: Page) => page.getByRole("dialog", { name: "Create " + TWIN });
export const confirmCreate = (page: Page) => confirmDialog(page).getByRole("button", { name: "Create twin", exact: true });

export async function openTwinFromTheSet(page: Page, scenario: string) {
  await open(page, "/sets/" + OLD, scenario);
  await page.getByRole("button", { name: "Twin as incremental" }).click();
  await expect(page).toHaveURL(/\/sets\/production\/auth-config\/twin$/);
}

export async function planWith(page: Page, scenario: string, domain = DOMAIN, name = "") {
  await open(page, "/sets/" + OLD + "/twin", scenario);
  await page.getByLabel("Repository domain").selectOption(domain);
  if (name !== "") await page.getByLabel("Name of the twin (optional)").fill(name);
  await showPlan(page).click();
  await expect(page.getByTestId("twin-plan")).toBeVisible();
}

export async function applyWith(page: Page, scenario: string) {
  await planWith(page, scenario);
  await createTwin(page).click();
  const dialog = confirmDialog(page);
  if ((await dialog.getByRole("checkbox").count()) > 0) await dialog.getByRole("checkbox").check();
  await confirmCreate(page).click();
  await expect(page.getByTestId("twin-result")).toBeVisible();
}
