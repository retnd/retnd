import { expect, test } from "@playwright/test";
import type { Locator, Page } from "@playwright/test";
import { open } from "./helpers";

const DRAINING = "mk-2026-09-03-a";
const FIRST_THAT_TAKES_IT = "usb_shelf";

async function byKey(page: Page): Promise<Locator> {
  await open(page, "/settings", "encryption-external-rotation");
  const card = page.locator("[data-encryption-card]");
  await card.locator('tr[data-key-id="' + DRAINING + '"]').getByRole("button", { name: "Re-encrypt…" }).click();
  const dlg = page.getByRole("dialog", { name: "Re-encrypt the copies under " + DRAINING });
  await expect(dlg.locator("[data-reencrypt-plan]")).toBeVisible();
  return dlg;
}

async function bySuite(page: Page): Promise<Locator> {
  await open(page, "/", "encryption-suite-lifecycle");
  await page.locator('[data-suite-health="age/v1"]').getByRole("button", { name: "Re-encrypt under current suite" }).click();
  const dlg = page.getByRole("dialog", { name: "Re-encrypt under current suite" });
  await expect(dlg.locator("[data-reencrypt-plan]")).toBeVisible();
  return dlg;
}

async function offered(dlg: Locator): Promise<string[]> {
  const labels = await dlg.getByRole("radiogroup", { name: "Destination" }).locator("label").allInnerTexts();
  return labels.map((l) => l.trim()).sort();
}

test.describe("#1517 the re-encrypt dry run proposes a medium that can take the copy", () => {
  test("by key: the only destination offered is the first configured medium that can take the copies, never local disk", async ({ page }) => {
    const dlg = await byKey(page);
    await expect(dlg.getByText("the engine proposed no destination")).toHaveCount(0);
    expect(await offered(dlg)).toEqual([FIRST_THAT_TAKES_IT]);
  });

  test("by key: every copy is proposed onto that medium and none is refused for local disk", async ({ page }) => {
    const dlg = await byKey(page);
    const rows = dlg.getByRole("table", { name: "Copies under this key" }).locator("tbody tr");
    await expect(rows).toHaveCount(9);
    await expect(rows.filter({ hasText: "would re-encrypt to " + FIRST_THAT_TAKES_IT })).toHaveCount(9);
    await expect(dlg).not.toContainText("plaintext by design");
    await expect(rows.filter({ hasText: /re-encrypt to local\b/ })).toHaveCount(0);
  });

  test("by key: the proposed medium arms the run, and the run starts onto it", async ({ page }) => {
    const dlg = await byKey(page);
    await dlg.getByRole("radio", { name: FIRST_THAT_TAKES_IT }).click();
    const run = dlg.getByRole("button", { name: "Re-encrypt 9 copies" });
    await expect(run).toBeEnabled();
    await expect(dlg.getByText("retnd encryption reencrypt --key " + DRAINING + " --to " + FIRST_THAT_TAKES_IT, { exact: true })).toBeVisible();
    await run.click();
    await expect(dlg.getByRole("status")).toContainText("Started: operation");
  });

  test("by suite: the same rule picks the destination, and a copy that medium already holds is refused there", async ({ page }) => {
    const dlg = await bySuite(page);
    expect(await offered(dlg)).toEqual([FIRST_THAT_TAKES_IT]);
    await dlg.getByRole("radio", { name: FIRST_THAT_TAKES_IT }).check();
    await expect(dlg.getByText(/same medium only/)).toBeVisible();
    await expect(dlg.getByRole("button", { name: "Re-encrypt 10 copies" })).toBeEnabled();
  });
});
