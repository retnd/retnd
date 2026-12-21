import { expect, test } from "@playwright/test";
import type { Locator, Page } from "@playwright/test";
import { open } from "./helpers";

const CARD = "[data-encryption-card]";

async function card(page: Page, scenario: string): Promise<Locator> {
  await open(page, "/settings", scenario);
  const c = page.locator(CARD);
  await expect(c).toBeVisible();
  await expect(c.getByRole("table", { name: "Keys" })).toBeVisible();
  return c;
}

const chip = (c: Locator) => c.locator(".card__header [data-echip]");
const cell = (c: Locator, label: string) =>
  c
    .locator("dl")
    .first()
    .locator("> div")
    .filter({ has: c.page().locator("dt", { hasText: new RegExp("^" + label + "$") }) })
    .locator("dd");

test.describe("#1516 holder-key unresolved: a reference the engine has not resolved is not drawn as resolving", () => {
  test("after a patch to a reference that does not resolve, the chip reads not checked yet instead of borrowing the old key's state", async ({ page }) => {
    const c = await card(page, "encryption-external-replace");
    await expect(chip(c)).toHaveAttribute("data-state", "key-external-file");
    await c.getByRole("button", { name: "Use an external key reference instead" }).click();
    const dlg = page.getByRole("dialog", { name: "Use an external key reference" });
    await dlg.getByRole("checkbox", { name: "Keep the current reference for reading copies already written" }).uncheck();
    await dlg.getByLabel("Environment variable").check();
    await dlg.getByLabel("Variable name").fill("EMPTY");
    await dlg.getByRole("button", { name: "Save reference" }).click();
    await expect(dlg).toBeHidden();
    await expect(cell(c, "Key holder")).toHaveText("env EMPTY");
    await expect(cell(c, "Key")).toHaveText(/\(not resolved yet\)$/);
    await expect(chip(c)).toHaveAttribute("data-state", "key-external-unchecked");
  });
});
