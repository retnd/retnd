import { expect, test } from "@playwright/test";
import type { Locator, Page } from "@playwright/test";
import { open } from "./helpers";
const KEY = {
  provided: "xk-2026-11-02-a",
  stranded: "xk-2026-06-14-a",
  managedSuperseded: "mk-2026-09-03-a",
  externalSuperseded: "xk-2026-03-20-a",
  managedUnreachable: "mk-2026-05-05-a",
  managedRetired: "mk-2026-02-11-a"
} as const;

const SCENARIO = {
  rotation: "encryption-external-rotation",
  unchecked: "encryption-external-unchecked",
  writer: "encryption-external-writer",
  replace: "encryption-external-replace"
} as const;

const CARD = "[data-encryption-card]";

async function card(page: Page, scenario: string): Promise<Locator> {
  await open(page, "/settings", scenario);
  const c = page.locator(CARD);
  await expect(c).toBeVisible();
  await expect(c.locator("tr[data-key-id]").first()).toBeVisible();
  return c;
}

const keyRow = (c: Locator, id: string) => c.locator('tr[data-key-id="' + id + '"]');

const dialog = (page: Page, name: string | RegExp) => page.getByRole("dialog", { name });
const SIZE = /[\d.]+ (B|KB|MB|GB|TB)/;

async function openRetire(c: Locator, page: Page, id: string) {
  await keyRow(c, id).getByRole("button", { name: "Retire" }).click();
  return dialog(page, "Retire " + id + "?");
}

test.describe("#1516 retire-shows-the-count-first", () => {
  test("a key with copies leads with the count, a way out, and both commands", async ({ page }) => {
    const c = await card(page, SCENARIO.rotation);
    const dlg = await openRetire(c, page, KEY.managedSuperseded);
    const lead = dlg.locator("[data-retire-count]");
    await expect(lead).toContainText("9 active copies still record " + KEY.managedSuperseded + ", so retiring it now is refused.");
    await expect(lead.getByRole("button", { name: "Re-encrypt these copies…" })).toBeVisible();
    await expect(dlg.getByRole("button", { name: "Retire key" })).toBeEnabled();
    await expect(dlg.getByText("retnd encryption key retire " + KEY.managedSuperseded, { exact: true })).toBeVisible();
    await expect(dlg.getByText("retnd encryption reencrypt --key " + KEY.managedSuperseded + " --dry-run", { exact: true })).toBeVisible();
  });

  test("the count comes before the explanatory paragraph", async ({ page }) => {
    const c = await card(page, SCENARIO.rotation);
    const dlg = await openRetire(c, page, KEY.managedSuperseded);
    const order = await dlg.evaluate((d) => {
      const text = d.textContent ?? "";
      return [text.indexOf("9 active copies"), text.indexOf("A key that no active copy records")];
    });
    expect(order[0]).toBeGreaterThanOrEqual(0);
    expect(order[1] === -1 || order[0] < order[1]).toBe(true);
  });

  test("pressing Retire anyway shows the server's refusal in place, naming the dry run", async ({ page }) => {
    const c = await card(page, SCENARIO.rotation);
    const dlg = await openRetire(c, page, KEY.managedSuperseded);
    await dlg.getByRole("button", { name: "Retire key" }).click();
    const refusal = dlg.locator("[data-retire-refusal]");
    await expect(refusal).toContainText("9 ACTIVE copies still record it");
    await expect(refusal).toContainText("start with `retnd encryption reencrypt --key " + KEY.managedSuperseded + " --dry-run`");
    await expect(keyRow(c, KEY.managedSuperseded).locator("[data-key-state]")).toHaveText("Superseded");
  });

  test("a key with no copies shows no count and retires to Retired", async ({ page }) => {
    const c = await card(page, SCENARIO.rotation);
    const dlg = await openRetire(c, page, KEY.externalSuperseded);
    await expect(dlg.locator("[data-retire-count]")).toHaveCount(0);
    await dlg.getByRole("button", { name: "Retire key" }).click();
    await expect(dlg).toBeHidden();
    await expect(keyRow(c, KEY.externalSuperseded).locator("[data-key-state]")).toHaveText("Retired");
  });
});

test.describe("#1516 reencrypt-by-key", () => {
  async function openFromRow(c: Locator, page: Page) {
    await keyRow(c, KEY.managedSuperseded).getByRole("button", { name: "Re-encrypt…" }).click();
    return dialog(page, "Re-encrypt the copies under " + KEY.managedSuperseded);
  }

  test("starts from the key row, asks for the dry run scoped to the key, and never starts by itself", async ({ page }) => {
    const c = await card(page, SCENARIO.rotation);
    const dlg = await openFromRow(c, page);
    await expect(dlg.getByText("retnd encryption reencrypt --key " + KEY.managedSuperseded + " --dry-run", { exact: true })).toBeVisible();
    await expect(dlg.getByRole("radiogroup", { name: "Destination" }).getByRole("radio")).toHaveCount(2);
    await expect(dlg.getByRole("button", { name: "Choose a destination" })).toBeDisabled();
    await expect(dlg.getByRole("status")).toHaveCount(0);
    await page.mouse.move(0, 0);
    await page.keyboard.press("Escape");
    await expect(dlg).toBeHidden();
  });

  test("the retire dialog's Re-encrypt these copies button opens the same dialog", async ({ page }) => {
    const c = await card(page, SCENARIO.rotation);
    const retire = await openRetire(c, page, KEY.managedSuperseded);
    await retire.getByRole("button", { name: "Re-encrypt these copies…" }).click();
    await expect(retire).toBeHidden();
    await expect(dialog(page, "Re-encrypt the copies under " + KEY.managedSuperseded)).toBeVisible();
  });

  test("states the bytes it would read and write, per medium, and follows the chosen destination", async ({ page }) => {
    const c = await card(page, SCENARIO.rotation);
    const dlg = await openFromRow(c, page);
    const bytes = dlg.locator("[data-reencrypt-bytes]");
    await dlg.getByRole("radio", { name: "offsite_cold" }).click();
    await expect(bytes.getByText(new RegExp("^would read " + SIZE.source + " from offsite_s3 \\(the copies as stored\\)$"))).toBeVisible();
    await expect(bytes.getByText(new RegExp("^would write at most " + SIZE.source + " to offsite_cold, and read it back once to verify it$"))).toBeVisible();
    await expect(bytes.getByText("a run that resumes after an interruption reads it once more before retiring the old copy")).toBeVisible();
    await expect(bytes.getByText("2 copies have no recorded size and are not in these totals")).toBeVisible();
    await expect(bytes).not.toContainText("offsite_b2");
    await dlg.getByRole("radio", { name: "offsite_b2" }).click();
    await expect(bytes.getByText(new RegExp("^would write at most " + SIZE.source + " to offsite_b2, and read it back once to verify it$"))).toBeVisible();
    await expect(bytes).not.toContainText("offsite_cold");
  });

  test("talks in bytes only, never money", async ({ page }) => {
    const c = await card(page, SCENARIO.rotation);
    const dlg = await openFromRow(c, page);
    await dlg.getByRole("radio", { name: "offsite_cold" }).click();
    await expect(dlg.locator("[data-reencrypt-bytes]")).toBeVisible();
    await expect(dlg).not.toContainText(/[$€£]|\bcost(s)?\b|\bprice\b|\bbill/i);
  });

  test("lists each copy with its verdict, and arms the run only after the scoped dry run", async ({ page }) => {
    const c = await card(page, SCENARIO.rotation);
    const dlg = await openFromRow(c, page);
    await expect(dlg.getByRole("table", { name: "Copies under this key" }).getByRole("row")).not.toHaveCount(1);
    await expect(dlg.getByRole("button", { name: /^Re-encrypt \d+ cop/ })).toHaveCount(0);
    await dlg.getByRole("radio", { name: "offsite_cold" }).click();
    const run = dlg.getByRole("button", { name: "Re-encrypt 9 copies" });
    await expect(run).toBeEnabled();
    await expect(dlg.getByText("retnd encryption reencrypt --key " + KEY.managedSuperseded + " --to offsite_cold", { exact: true })).toBeVisible();
    await expect(dlg.getByRole("status")).toHaveCount(0);
    await run.click();
    await expect(dlg.getByRole("status")).toContainText("Started: operation");
  });

  test("an active key offers no Re-encrypt, and a key with no copies offers none either", async ({ page }) => {
    const c = await card(page, SCENARIO.rotation);
    await expect(keyRow(c, KEY.provided).getByRole("button", { name: "Re-encrypt…" })).toHaveCount(0);
    await expect(keyRow(c, KEY.externalSuperseded).getByRole("button", { name: "Re-encrypt…" })).toHaveCount(0);
  });

  test("Re-encrypt… explains itself in a tooltip", async ({ page }) => {
    const c = await card(page, SCENARIO.rotation);
    await keyRow(c, KEY.managedSuperseded).getByRole("button", { name: "Re-encrypt…" }).hover();
    await expect(page.locator(".tooltip__pop:visible")).toContainText("Nothing starts until you press Re-encrypt");
  });
});
