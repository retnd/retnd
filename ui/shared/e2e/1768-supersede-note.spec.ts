import { expect, test } from "@playwright/test";
import type { Locator, Page } from "@playwright/test";
import { open } from "./helpers";

const OLD = "xk-2026-06-14-a";
const CURRENT = "xk-2026-11-02-a";
const OVERCLAIM = "no longer written by any provider";
const KEPT_NOTE = "last yielded by a reference kept for reading";
const NEWER_NOTE = "a newer active external key exists";

async function card(page: Page, scenario: string): Promise<Locator> {
  await open(page, "/settings", scenario);
  const c = page.locator("[data-encryption-card]");
  await expect(c.locator("tr[data-key-id]").first()).toBeVisible();
  return c;
}

const keyRow = (c: Locator, id: string) => c.locator('tr[data-key-id="' + id + '"]');

test.describe("#1768 the Supersede note says only what is true for its key", () => {
  test("a key a reference kept for reading last yielded says so, and never that no provider writes it", async ({ page }) => {
    const c = await card(page, "encryption-external-rotation");
    const note = keyRow(c, OLD).locator("[data-supersede-prompt]");
    await expect(note).toHaveText(KEPT_NOTE);
    await expect(note).not.toContainText(OVERCLAIM);
  });

  test("a key only a newer key has overtaken says that, and never that no provider writes it", async ({ page }) => {
    const c = await card(page, "encryption-external-newer");
    const note = keyRow(c, OLD).locator("[data-supersede-prompt]");
    await expect(note).toHaveText(NEWER_NOTE);
    await expect(note).not.toContainText(OVERCLAIM);
  });

  test("the row and the server agree when a set's own provider still yields the key", async ({ page }) => {
    const c = await card(page, "encryption-external-writer");
    const row = keyRow(c, OLD);
    await expect(row.locator("[data-supersede-prompt]")).not.toContainText(OVERCLAIM);
    await expect(row.locator("[data-supersede-prompt]")).toHaveText(KEPT_NOTE);
    await row.getByRole("button", { name: "Supersede" }).click();
    const dlg = page.getByRole("dialog", { name: "Supersede " + OLD + "?" });
    await dlg.getByRole("button", { name: "Supersede", exact: true }).click();
    await expect(dlg.getByRole("alert")).toContainText("still yields key " + OLD);
    await dlg.getByRole("button", { name: "Not now" }).click();
    await expect(row.locator("[data-key-state]")).toHaveText("Active");
    await expect(row.locator("[data-supersede-prompt]")).not.toContainText(OVERCLAIM);
  });

  test("the newer key's own row carries no Supersede note", async ({ page }) => {
    const c = await card(page, "encryption-external-newer");
    await expect(keyRow(c, CURRENT).locator("[data-supersede-prompt]")).toHaveCount(0);
    await expect(keyRow(c, CURRENT).getByRole("button", { name: "Supersede" })).toHaveCount(0);
  });

  test("with no external provider left anywhere, the plain claim is still made", async ({ page }) => {
    const c = await card(page, "encryption-external-orphan");
    await expect(keyRow(c, OLD).locator("[data-supersede-prompt]")).toHaveText(OVERCLAIM);
  });
});
