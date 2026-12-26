import { expect, test } from "@playwright/test";
import type { Locator, Page } from "@playwright/test";
import { measureContrast, open, setTheme } from "./helpers";

const CARD = "[data-encryption-card]";
const STRANDED = "xk-2026-03-20-a";

async function card(page: Page): Promise<Locator> {
  await open(page, "/settings", "encryption-external-stranded");
  const c = page.locator(CARD);
  await expect(c).toBeVisible();
  await expect(c.locator("tr[data-key-id]").first()).toBeVisible();
  return c;
}

const dialog = (page: Page, name: string | RegExp) => page.getByRole("dialog", { name });

test.describe("#1517 giving up copies for good, in the browser", () => {
  test("forgetting a reference that has not resolved needs the confirmation that names the copies", async ({ page }) => {
    const c = await card(page);
    await c.locator("[data-kept-reference]").getByRole("button", { name: "Forget" }).click();
    const dlg = dialog(page, "Forget this reference?");
    const confirm = dlg.getByRole("button", { name: "Give up the copies and forget" });
    await expect(dlg.locator("[data-give-up-key=" + STRANDED + "]")).toHaveText(STRANDED + ": 4 ACTIVE copies");
    await expect(confirm).toBeDisabled();
    await expect(dlg.getByText("retnd encryption policy patch --forget-previous 'env RETND_OLD_KEY'", { exact: true })).toBeVisible();
    await dlg.getByRole("checkbox").check();
    await expect(confirm).toBeEnabled();
    await expect(dlg.getByText("retnd encryption policy patch --forget-previous 'env RETND_OLD_KEY' --give-up-copies-of " + STRANDED, { exact: true })).toBeVisible();
    await confirm.click();
    await expect(c.locator("[data-kept-reference]")).toHaveCount(0);
  });

  test("removing the block names the external keys whose copies would stop opening", async ({ page }) => {
    const c = await card(page);
    await c.getByRole("button", { name: "Remove the policy block" }).click();
    const dlg = dialog(page, "Remove the encryption block?");
    const confirm = dlg.getByRole("button", { name: "Give up the copies and remove the block" });
    await expect(dlg.locator("[data-give-up-key=" + STRANDED + "]")).toBeVisible();
    await expect(confirm).toBeDisabled();
    await dlg.getByRole("checkbox").check();
    await expect(confirm).toBeEnabled();
    await expect(dlg.getByText(/retnd encryption policy reset --give-up-copies-of .*xk-2026-03-20-a/)).toBeVisible();
  });

  for (const theme of ["light", "dark"] as const) {
    test("the confirmation meets AA in " + theme, async ({ page }) => {
      const c = await card(page);
      await setTheme(page, theme);
      await c.locator("[data-kept-reference]").getByRole("button", { name: "Forget" }).click();
      const dlg = dialog(page, "Forget this reference?");
      await expect(dlg.locator("[data-give-up]")).toBeVisible();
      expect(await measureContrast(page, "1517 give up " + theme, "[role=dialog] [data-give-up]")).toEqual([]);
      expect(await measureContrast(page, "1517 give up note " + theme, CARD + " [data-kept-references]")).toEqual([]);
    });
  }

  test("a key file that goes away while the engine runs turns Forget into the confirmation, not a dead button", async ({ page }) => {
    await open(page, "/settings", "encryption-external-file-gone");
    const c = page.locator(CARD);
    const kept = c.locator("[data-kept-reference]");
    await expect(kept.getByRole("button", { name: "Forget" })).toBeEnabled();
    await expect(kept.locator("[data-forget-off]")).toHaveCount(0);
    await expect(kept.locator("[data-forget-note]")).toHaveText("This reference no longer resolves, so what it opens cannot be counted: Forget asks you to confirm.");
    await kept.getByRole("button", { name: "Forget" }).click();
    const dlg = dialog(page, "Forget this reference?");
    await expect(dlg).toContainText("This reference no longer resolves, so what it opens cannot be counted");
    await expect(dlg.locator("[data-give-up-key=" + "xk-2026-06-14-a" + "]")).toBeVisible();
    await expect(dlg.getByRole("button", { name: "Give up the copies and forget" })).toBeDisabled();
  });

  test("removing the block says one thing per case and lists only the keys its references open", async ({ page }) => {
    await open(page, "/settings", "encryption-external-forgettable");
    const c = page.locator(CARD);
    await c.getByRole("button", { name: "Remove the policy block" }).click();
    const dlg = dialog(page, "Remove the encryption block?");
    await expect(dlg).toContainText("will not open again");
    await expect(dlg).not.toContainText("stay readable through their recorded keys");
    await expect(dlg.locator("[data-give-up-key]")).not.toHaveCount(0);
  });

  test("removing the block does not call a key given up earlier readable", async ({ page }) => {
    await open(page, "/settings", "encryption-external-given-up");
    const c = page.locator(CARD);
    await c.getByRole("button", { name: "Remove the policy block" }).click();
    const dlg = dialog(page, "Remove the encryption block?");
    await expect(dlg).toContainText("a key you gave up earlier stay unreadable");
    await expect(dlg).not.toContainText("stay encrypted and stay readable through their recorded keys.");
  });

  test("a refused give-up clears the tick, so the repeat needs a fresh decision", async ({ page }) => {
    await open(page, "/settings", "encryption-external-file-back");
    const c = page.locator(CARD);
    await c.locator("[data-kept-reference]").getByRole("button", { name: "Forget" }).click();
    const dlg = dialog(page, "Forget this reference?");
    const tick = dlg.getByRole("checkbox");
    await tick.check();
    const confirm = dlg.getByRole("button", { name: "Give up the copies and forget" });
    await confirm.click();
    await expect(dlg.getByRole("alert")).toContainText("opens it again");
    await expect(tick).not.toBeChecked();
    await expect(confirm).toBeDisabled();
    await tick.check();
    await confirm.click();
    await expect(dlg).toHaveCount(0);
  });

  test("removing the block with nothing at stake keeps the plain sentence", async ({ page }) => {
    await open(page, "/settings", "encryption-on");
    const c = page.locator(CARD);
    await c.getByRole("button", { name: "Remove the policy block" }).click();
    const dlg = dialog(page, "Remove the encryption block?");
    await expect(dlg).toContainText("stay readable through their recorded keys");
    await expect(dlg).not.toContainText("will not open again");
    await expect(dlg.locator("[data-give-up-key]")).toHaveCount(0);
  });
});
