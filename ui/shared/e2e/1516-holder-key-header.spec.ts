import { expect, test } from "@playwright/test";
import type { Locator, Page } from "@playwright/test";
import { measureContrast, open, setTheme, spaGo } from "./helpers";

const CARD = "[data-encryption-card]";

const KEY = {
  deployment: "xk-2026-11-02-a",
  setsOwn: "xk-2026-12-01-a",
  replaced: "xk-2026-06-14-a",
  unchecked: "xk-2026-12-17-a"
} as const;

async function card(page: Page, scenario: string): Promise<Locator> {
  await open(page, "/settings", scenario);
  const c = page.locator(CARD);
  await expect(c).toBeVisible();
  await expect(c.getByRole("table", { name: "Keys" })).toBeVisible();
  return c;
}

const chip = (c: Locator) => c.locator(".card__header [data-echip]");
const facts = (c: Locator) => c.locator("dl").first();
const cell = (c: Locator, label: string) =>
  facts(c)
    .locator("> div")
    .filter({ has: c.page().locator("dt", { hasText: new RegExp("^" + label + "$") }) })
    .locator("dd");
const keyRows = (c: Locator) => c.locator("tr[data-key-id]");

async function replaceReference(page: Page, c: Locator, path: string) {
  await c.getByRole("button", { name: "Use an external key reference instead" }).click();
  const dlg = page.getByRole("dialog", { name: "Use an external key reference" });
  await dlg.getByRole("checkbox", { name: "Keep the current reference for reading copies already written" }).uncheck();
  await dlg.getByRole("textbox", { name: "Path to the key file" }).fill(path);
  await dlg.getByRole("button", { name: "Save reference" }).click();
  await expect(dlg).toBeHidden();
}

test.describe("#1516 holder-key: the header names the key the reference in force yields", () => {
  test("after the reference is replaced and before a backup registers its key, the header names the new reference's key, not the old one", async ({ page }) => {
    const c = await card(page, "encryption-external-replace");
    await expect(cell(c, "Key")).toHaveText(KEY.replaced);
    await replaceReference(page, c, "/etc/retnd/keys/age-2027.txt");
    await expect(cell(c, "Key holder")).toHaveText("file /etc/retnd/keys/age-2027.txt");
    await expect(keyRows(c)).toHaveCount(1);
    await expect(cell(c, "Key")).toHaveText(/^xk-/);
    await expect(cell(c, "Key")).not.toHaveText(KEY.replaced);
    await expect(cell(c, "Created")).toHaveText("no copy written under it yet");
    await expect(chip(c)).toHaveAttribute("data-state", "key-external-file");
    await expect(chip(c)).toContainText("External key file active");
  });

  test("a set's own reference whose key registered later does not stand in for the deployment's", async ({ page }) => {
    const c = await card(page, "encryption-external-set");
    await expect(c.locator('tr[data-key-id="' + KEY.setsOwn + '"]')).toBeVisible();
    await expect(cell(c, "Key")).toHaveText(KEY.deployment);
    await expect(cell(c, "Key holder")).toHaveText("file /etc/retnd/keys/age-2026.txt");
  });

  test("a reference the engine has not resolved yet says so next to the key it falls back to", async ({ page }) => {
    const c = await card(page, "encryption-external-unchecked");
    await expect(cell(c, "Key holder")).toHaveText("env RETND_KEY_2027");
    await expect(cell(c, "Key")).toHaveText(KEY.unchecked + " (not resolved yet)");
    await expect(chip(c)).toHaveAttribute("data-state", "key-external-unchecked");
  });

  test("keeping a set's own reference keeps it with the set's key, not the deployment's", async ({ page }) => {
    await open(page, "/sets/production/auth-config", "encryption-external-set");
    const set = page.locator("[data-set-encryption]");
    await expect(set).toBeVisible();
    await set.getByRole("button", { name: "Use a different key reference for this set" }).click();
    await set.getByRole("textbox", { name: "Path to the key file" }).fill("/etc/retnd/keys/set-2026.txt");
    await expect(set.getByRole("checkbox", { name: "Keep the current reference for reading copies already written" })).toBeChecked();
    await set.getByRole("button", { name: "Save reference for this set" }).click();
    await expect(set.getByText("Key: file /etc/retnd/keys/set-2026.txt")).toBeVisible();
    await spaGo(page, "/settings");
    const kept = page.locator(CARD + " [data-kept-reference]");
    await expect(kept).toHaveCount(1);
    await expect(kept.nth(0)).toContainText("file /etc/retnd/keys/set-2025.txt");
    await expect(kept.nth(0)).toContainText("last yielded " + KEY.setsOwn);
    await expect(kept.nth(0)).not.toContainText(KEY.deployment);
  });

  for (const theme of ["light", "dark"] as const) {
    test("the header after a replace, and the fallback, meet WCAG AA in " + theme, async ({ page }) => {
      const c = await card(page, "encryption-external-replace");
      await replaceReference(page, c, "/etc/retnd/keys/age-2027.txt");
      await expect(cell(c, "Created")).toHaveText("no copy written under it yet");
      await setTheme(page, theme);
      expect(await measureContrast(page, "1516 holder-key replaced " + theme, CARD + " dl"), theme).toEqual([]);
      const u = await card(page, "encryption-external-unchecked");
      await expect(cell(u, "Key")).toHaveText(KEY.unchecked + " (not resolved yet)");
      await setTheme(page, theme);
      expect(await measureContrast(page, "1516 holder-key unresolved " + theme, CARD + " dl"), theme).toEqual([]);
    });
  }
});
