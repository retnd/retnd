import { expect, test } from "@playwright/test";
import type { Locator, Page } from "@playwright/test";
import { measureContrast, open, setTheme, spaGo } from "./helpers";

const SET = "production/auth-config";
const SET_PATH = "/sets/" + SET;
const OLD_SET_REFERENCE = "file: /etc/retnd/keys/set-2025.txt";
const NEW_FILE = "/etc/retnd/keys/set-2026.txt";

const SCENARIO = {
  copies: "encryption-external-set",
  empty: "encryption-external-set-empty",
  inherited: "encryption-confirmed"
} as const;

const KEEP_LABEL = "Keep the current reference for reading copies already written";
const ECHO = "retnd encryption backup-set " + SET + " --mode required --external-file " + NEW_FILE;

async function setCard(page: Page, scenario: string): Promise<Locator> {
  await open(page, SET_PATH, scenario);
  const card = page.locator("[data-set-encryption]");
  await expect(card).toBeVisible();
  return card;
}

async function openOwnKey(card: Locator): Promise<Locator> {
  await card.getByRole("button", { name: "Use a different key reference for this set" }).click();
  return card.getByRole("textbox", { name: "Path to the key file" });
}

test.describe("#1516 keep-checkbox-on-the-set-card", () => {
  test("is ticked by default when the set already has its own external reference and its key has copies, and the echo carries --keep-previous", async ({ page }) => {
    const card = await setCard(page, SCENARIO.copies);
    const path = await openOwnKey(card);
    const keep = card.getByRole("checkbox", { name: KEEP_LABEL });
    await expect(keep).toBeChecked();
    await path.fill(NEW_FILE);
    await expect(card.getByText(ECHO + " --keep-previous", { exact: true })).toBeVisible();
    await keep.uncheck();
    await expect(card.getByText(ECHO, { exact: true })).toBeVisible();
    await expect(card.getByText(ECHO + " --keep-previous", { exact: true })).toHaveCount(0);
  });

  test("says which reference moves into Kept for reading and what stays readable", async ({ page }) => {
    const card = await setCard(page, SCENARIO.copies);
    await openOwnKey(card);
    const why = card.locator(".ekeep__why");
    await expect(why).toContainText(OLD_SET_REFERENCE);
    await expect(why).toContainText("moves into Kept for reading");
    await expect(why).toContainText("stay readable until you re-encrypt them and retire their key");
  });

  test("is not ticked by default when no key has copies, and ticking it adds the flag to the echo", async ({ page }) => {
    const card = await setCard(page, SCENARIO.empty);
    const path = await openOwnKey(card);
    const keep = card.getByRole("checkbox", { name: KEEP_LABEL });
    await expect(keep).toBeVisible();
    await expect(keep).not.toBeChecked();
    await path.fill(NEW_FILE);
    await expect(card.getByText(ECHO, { exact: true })).toBeVisible();
    await keep.check();
    await expect(card.getByText(ECHO + " --keep-previous", { exact: true })).toBeVisible();
  });

  test("is ticked by default when the deployment's newest key has no copies yet and an older key still has them", async ({ page }) => {
    await open(page, "/settings", SCENARIO.copies);
    const settings = page.locator("[data-encryption-card]");
    await expect(settings).toBeVisible();
    await settings.getByRole("button", { name: "Use an external key reference instead" }).click();
    const dlg = page.getByRole("dialog", { name: "Use an external key reference" });
    await dlg.getByRole("textbox", { name: "Path to the key file" }).fill("/etc/retnd/keys/age-2027.txt");
    await dlg.getByRole("checkbox", { name: KEEP_LABEL }).uncheck();
    await dlg.getByRole("button", { name: "Save reference" }).click();
    await expect(dlg).toBeHidden();
    await expect(settings.locator('tr[data-key-id^="xk-"]')).toHaveCount(2);
    await spaGo(page, SET_PATH);
    const card = page.locator("[data-set-encryption]");
    await expect(card).toBeVisible();
    await openOwnKey(card);
    await expect(card.getByRole("checkbox", { name: KEEP_LABEL })).toBeChecked();
  });

  test("is not drawn when the set has no external reference of its own", async ({ page }) => {
    const card = await setCard(page, SCENARIO.inherited);
    const path = await openOwnKey(card);
    await path.fill(NEW_FILE);
    await expect(card.getByRole("checkbox", { name: KEEP_LABEL })).toHaveCount(0);
    await expect(card.getByText("--keep-previous")).toHaveCount(0);
  });

  test("saving with it ticked keeps the replaced reference, listed under Kept for reading on Settings", async ({ page }) => {
    const card = await setCard(page, SCENARIO.copies);
    const path = await openOwnKey(card);
    await path.fill(NEW_FILE);
    await card.getByRole("button", { name: "Save reference for this set" }).click();
    await expect(card.getByRole("button", { name: "Save reference for this set" })).toHaveCount(0);
    await expect(card.getByText("Key: file: " + NEW_FILE)).toBeVisible();
    await spaGo(page, "/settings");
    const kept = page.locator("[data-encryption-card] [data-kept-reference]");
    await expect(kept).toHaveCount(1);
    await expect(kept.nth(0)).toContainText(OLD_SET_REFERENCE);
  });

  test("saving with it unticked keeps nothing for reading", async ({ page }) => {
    const card = await setCard(page, SCENARIO.copies);
    const path = await openOwnKey(card);
    await card.getByRole("checkbox", { name: KEEP_LABEL }).uncheck();
    await path.fill(NEW_FILE);
    await card.getByRole("button", { name: "Save reference for this set" }).click();
    await expect(card.getByText("Key: file: " + NEW_FILE)).toBeVisible();
    await spaGo(page, "/settings");
    await expect(page.locator("[data-encryption-card]")).toBeVisible();
    await expect(page.locator("[data-encryption-card] [data-kept-reference]")).toHaveCount(0);
  });

  test("the checkbox explains itself from the tooltip registry", async ({ page }) => {
    const card = await setCard(page, SCENARIO.copies);
    await openOwnKey(card);
    await card.getByText(KEEP_LABEL).hover();
    await expect(page.locator(".tooltip__pop:visible")).toContainText("this set's own reference");
  });

  for (const theme of ["light", "dark"] as const) {
    test(`the card with the keep box open meets WCAG AA in ${theme}`, async ({ page }) => {
      const card = await setCard(page, SCENARIO.copies);
      await openOwnKey(card);
      await expect(card.getByRole("checkbox", { name: KEEP_LABEL })).toBeVisible();
      await setTheme(page, theme);
      expect(await measureContrast(page, "1516 set keep " + theme, "[data-set-encryption]"), theme).toEqual([]);
    });
  }
});
