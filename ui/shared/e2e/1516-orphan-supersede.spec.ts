import { expect, test } from "@playwright/test";
import type { Locator, Page } from "@playwright/test";
import { open } from "./helpers";

const STRANDED = "xk-2026-06-14-a";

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
