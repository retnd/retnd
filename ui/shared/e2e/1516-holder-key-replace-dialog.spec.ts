import { expect, test } from "@playwright/test";
import type { Locator, Page } from "@playwright/test";
import { open } from "./helpers";

const CARD = "[data-encryption-card]";
const KEEP = "Keep the current reference for reading copies already written";

async function card(page: Page, scenario: string): Promise<Locator> {
  await open(page, "/settings", scenario);
  const c = page.locator(CARD);
  await expect(c).toBeVisible();
  await expect(c.getByRole("table", { name: "Keys" })).toBeVisible();
  return c;
}

async function openReplace(page: Page, c: Locator): Promise<Locator> {
  await c.getByRole("button", { name: "Use an external key reference instead" }).click();
  const dlg = page.getByRole("dialog", { name: "Use an external key reference" });
  await expect(dlg).toBeVisible();
  return dlg;
}

test.describe("#1516 holder-key replace dialog: the copies it counts are the ones under the key the reference in force yields", () => {
  test("a set's own key registered later does not stand in for the deployment's copies", async ({ page }) => {
    const c = await card(page, "encryption-external-set");
    const dlg = await openReplace(page, c);
    await expect(dlg.locator(".ekeep__why")).toContainText("The 31 copies under the old key");
    await expect(dlg.getByRole("checkbox", { name: KEEP })).toBeChecked();
  });

  test("after a replace, the new reference's key has no copies yet, so the dialog counts none and does not tick keep", async ({ page }) => {
    const c = await card(page, "encryption-external-replace");
    const first = await openReplace(page, c);
    await first.getByRole("checkbox", { name: KEEP }).uncheck();
    await first.getByRole("textbox", { name: "Path to the key file" }).fill("/etc/retnd/keys/age-2027.txt");
    await first.getByRole("button", { name: "Save reference" }).click();
    await expect(first).toBeHidden();
    await expect(c.locator("dl").first().getByText("no copy written under it yet")).toBeVisible();
    const again = await openReplace(page, c);
    await expect(again.locator(".ekeep__why")).toContainText("Copies already written under the old key");
    await expect(again.locator(".ekeep__why")).not.toContainText("12 copies");
    await expect(again.getByRole("checkbox", { name: KEEP })).not.toBeChecked();
  });
});
