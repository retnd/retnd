import { expect, test } from "@playwright/test";
import type { Locator, Page } from "@playwright/test";
import { open } from "./helpers";

const STRANDED = "xk-2026-06-14-a";
const MANAGED_SUPERSEDED = "mk-2026-09-03-a";

async function card(page: Page, scenario: string): Promise<Locator> {
  await open(page, "/settings", scenario);
  const c = page.locator("[data-encryption-card]");
  await expect(c.locator("tr[data-key-id]").first()).toBeVisible();
  return c;
}

const keyRow = (c: Locator, id: string) => c.locator('tr[data-key-id="' + id + '"]');

test.describe("#1516 supersede with no external provider left", () => {
  test("an external key left behind after the deployment moved to a managed key is offered Supersede, and confirming makes it Superseded", async ({ page }) => {
    const c = await card(page, "encryption-external-orphan");
    const row = keyRow(c, STRANDED);
    await expect(row.locator("[data-key-state]")).toHaveText("Active");
    await expect(row.locator("[data-supersede-prompt]")).toHaveText("no longer written by any provider");
    await row.getByRole("button", { name: "Supersede" }).click();
    await page.getByRole("dialog", { name: "Supersede " + STRANDED + "?" }).getByRole("button", { name: "Supersede", exact: true }).click();
    await expect(row.locator("[data-key-state]")).toHaveText("Superseded");
    await expect(row.getByRole("button", { name: "Retire" })).toBeVisible();
  });
});

test.describe("#1516 focus goes back to the control that opened the dialog", () => {
  test("Escape on the Supersede dialog returns focus to the row's Supersede button", async ({ page }) => {
    const c = await card(page, "encryption-external-rotation");
    const opener = keyRow(c, STRANDED).getByRole("button", { name: "Supersede" });
    await opener.focus();
    await page.keyboard.press("Enter");
    const dlg = page.getByRole("dialog", { name: "Supersede " + STRANDED + "?" });
    await expect(dlg.getByRole("button", { name: "Not now" })).toBeFocused();
    await page.keyboard.press("Escape");
    await expect(dlg).toBeHidden();
    await expect(opener).toBeFocused();
  });

  test("Cancel on the Forget dialog returns focus to Forget", async ({ page }) => {
    const c = await card(page, "encryption-external-rotation");
    const opener = c.locator("[data-kept-reference]").nth(1).getByRole("button", { name: "Forget" });
    await opener.click();
    const dlg = page.getByRole("dialog", { name: "Forget this reference?" });
    await dlg.getByRole("button", { name: "Cancel" }).click();
    await expect(dlg).toBeHidden();
    await expect(opener).toBeFocused();
  });

  test("Cancel on the retire dialog returns focus to Retire", async ({ page }) => {
    const c = await card(page, "encryption-external-rotation");
    const opener = keyRow(c, MANAGED_SUPERSEDED).getByRole("button", { name: "Retire" });
    await opener.click();
    const dlg = page.getByRole("dialog");
    await expect(dlg).toContainText("9 active copies still record " + MANAGED_SUPERSEDED);
    await dlg.getByRole("button", { name: "Cancel" }).click();
    await expect(dlg).toBeHidden();
    await expect(opener).toBeFocused();
  });
});
