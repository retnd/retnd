import { expect, test } from "@playwright/test";
import type { Locator, Page } from "@playwright/test";
import { measureContrast, open, setTheme } from "./helpers";

const CARD = "[data-encryption-card]";
const UNRESOLVED_NOTE = "This reference has not resolved, so what it opens cannot be counted: Forget asks you to confirm.";
const SCENARIO = {
  rotation: "encryption-external-rotation",
  forgettable: "encryption-external-forgettable"
} as const;

async function card(page: Page, scenario: string): Promise<Locator> {
  await open(page, "/settings", scenario);
  const c = page.locator(CARD);
  await expect(c).toBeVisible();
  await expect(c.locator("tr[data-key-id]").first()).toBeVisible();
  return c;
}

const kept = (c: Locator) => c.locator("[data-kept-reference]");

test.describe("#1516 forget-while-unresolved", () => {
  test("a kept reference that has not resolved has Forget on, and says it asks you to confirm", async ({ page }) => {
    const c = await card(page, SCENARIO.rotation);
    const unresolved = kept(c).nth(1);
    await expect(unresolved.locator("[data-kept-last]")).toHaveText("not resolved yet");
    await expect(unresolved.getByRole("button", { name: "Forget" })).toBeEnabled();
    await expect(unresolved.locator("[data-forget-note]")).toHaveText(UNRESOLVED_NOTE);
  });

  test("a reference with copies under its key keeps its own reason, not the unresolved one", async ({ page }) => {
    const c = await card(page, SCENARIO.rotation);
    const withCopies = kept(c).nth(0);
    await expect(withCopies.getByRole("button", { name: "Forget" })).toBeDisabled();
    await expect(withCopies.locator("[data-forget-off]")).toHaveText("Forget is off while xk-2026-06-14-a has 12 copies: they would stop opening.");
  });

  test("a reference that last yielded a key with no copies has Forget on, with no reason line", async ({ page }) => {
    const c = await card(page, SCENARIO.forgettable);
    await expect(kept(c)).toHaveCount(2);
    const empty = kept(c).nth(1);
    await expect(empty.locator("[data-kept-last]")).toHaveText("last yielded xk-2026-03-20-a");
    await expect(empty.getByRole("button", { name: "Forget" })).toBeEnabled();
    await expect(empty.locator("[data-forget-off]")).toHaveCount(0);
  });

  for (const theme of ["light", "dark"] as const) {
    test("the unresolved note meets AA in " + theme, async ({ page }) => {
      const c = await card(page, SCENARIO.rotation);
      await setTheme(page, theme);
      await expect(kept(c).nth(1).locator("[data-forget-note]")).toHaveText(UNRESOLVED_NOTE);
      expect(await measureContrast(page, "1516 forget unresolved " + theme, CARD + " [data-kept-references]")).toEqual([]);
    });
  }
});
