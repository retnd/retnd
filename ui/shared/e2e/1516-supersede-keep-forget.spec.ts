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
  replace: "encryption-external-replace",
  forgettable: "encryption-external-forgettable"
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
const kept = (c: Locator) => c.locator("[data-kept-reference]");

test.describe("#1516 kept-for-reading", () => {
  test("lists each kept reference with the key it last yielded, or says it has not resolved yet", async ({ page }) => {
    const c = await card(page, SCENARIO.rotation);
    await expect(c.locator("[data-kept-references]").getByText("Kept for reading", { exact: true })).toBeVisible();
    await expect(kept(c)).toHaveCount(2);
    await expect(kept(c).nth(0)).toContainText("file /etc/retnd/keys/age-2025.txt");
    await expect(kept(c).nth(0).locator("[data-kept-last]")).toHaveText("last yielded " + KEY.stranded);
    await expect(kept(c).nth(1)).toContainText("env RETND_OLD_KEY");
    await expect(kept(c).nth(1).locator("[data-kept-last]")).toHaveText("not resolved yet");
  });

  test("Forget is off, with its reason, while that key's row shows copies, and on when it shows none", async ({ page }) => {
    const c = await card(page, SCENARIO.forgettable);
    await expect(kept(c).nth(0).getByRole("button", { name: "Forget" })).toBeDisabled();
    await expect(kept(c).nth(0).locator("[data-forget-off]")).toHaveText(
      "Forget is off while " + KEY.stranded + " has 12 copies: they would stop opening."
    );
    await expect(kept(c).nth(1).getByRole("button", { name: "Forget" })).toBeEnabled();
    await expect(kept(c).nth(1).locator("[data-forget-off]")).toHaveCount(0);
  });

  test("forgetting asks first, shows its command, and the reference leaves the list", async ({ page }) => {
    const c = await card(page, SCENARIO.forgettable);
    await kept(c).nth(1).getByRole("button", { name: "Forget" }).click();
    const dlg = dialog(page, "Forget this reference?");
    await expect(dlg).toContainText("Remove env RETND_OLD_KEY from the references kept for reading? Copies under its key would stop opening.");
    await expect(dlg.getByText("retnd encryption policy patch --forget-previous 'env RETND_OLD_KEY'", { exact: true })).toBeVisible();
    await dlg.getByRole("button", { name: "Cancel" }).click();
    await expect(kept(c)).toHaveCount(2);
    await kept(c).nth(1).getByRole("button", { name: "Forget" }).click();
    await dlg.getByRole("button", { name: "Forget", exact: true }).click();
    await expect(dlg).toBeHidden();
    await expect(kept(c)).toHaveCount(1);
    await expect(kept(c).nth(0)).toContainText("age-2025.txt");
  });
});

test.describe("#1516 supersede-from-durable-state", () => {
  test("an active external key a kept reference last yielded is offered Supersede on its row, with the reason", async ({ page }) => {
    const c = await card(page, SCENARIO.rotation);
    const row = keyRow(c, KEY.stranded);
    await expect(row.locator("[data-supersede-prompt]")).toHaveText("last yielded by a reference kept for reading");
    await expect(row.getByRole("button", { name: "Supersede" })).toBeVisible();
    await expect(keyRow(c, KEY.provided).getByRole("button", { name: "Supersede" })).toHaveCount(0);
    await expect(keyRow(c, KEY.managedSuperseded).getByRole("button", { name: "Supersede" })).toHaveCount(0);
  });

  test("a closed tab re-offers it: a fresh load of the card draws the same prompt", async ({ page }) => {
    const c = await card(page, SCENARIO.rotation);
    await expect(keyRow(c, KEY.stranded).getByRole("button", { name: "Supersede" })).toBeVisible();
    await page.reload();
    await expect(keyRow(page.locator("[data-encryption-card]"), KEY.stranded).getByRole("button", { name: "Supersede" })).toBeVisible();
  });

  test("the dialog says what it does and that it cannot be undone, and Not now changes nothing", async ({ page }) => {
    const c = await card(page, SCENARIO.rotation);
    await keyRow(c, KEY.stranded).getByRole("button", { name: "Supersede" }).click();
    const dlg = dialog(page, "Supersede " + KEY.stranded + "?");
    await expect(dlg).toContainText("Nothing new is written under " + KEY.stranded + " from now on.");
    await expect(dlg).toContainText("Copies already under it stay readable");
    await expect(dlg).toContainText("This cannot be undone.");
    await expect(dlg.getByText("retnd encryption key supersede " + KEY.stranded, { exact: true })).toBeVisible();
    await dlg.getByRole("button", { name: "Not now" }).click();
    await expect(dlg).toBeHidden();
    await expect(keyRow(c, KEY.stranded).locator("[data-key-state]")).toHaveText("Active");
  });

  test("confirming makes the key Superseded with Retire and a count of what is still under it", async ({ page }) => {
    const c = await card(page, SCENARIO.rotation);
    await keyRow(c, KEY.stranded).getByRole("button", { name: "Supersede" }).click();
    await dialog(page, "Supersede " + KEY.stranded + "?").getByRole("button", { name: "Supersede", exact: true }).click();
    const row = keyRow(c, KEY.stranded);
    await expect(row.locator("[data-key-state]")).toHaveText("Superseded");
    await expect(row.locator("[data-supersede-prompt]")).toHaveCount(0);
    await expect(row.getByRole("link", { name: "12 copies still under it" })).toBeVisible();
    await expect(row.getByRole("button", { name: "Retire" })).toBeVisible();
  });

  test("a refusal is shown in place, whole, and the key stays Active", async ({ page }) => {
    const c = await card(page, SCENARIO.writer);
    await keyRow(c, KEY.stranded).getByRole("button", { name: "Supersede" }).click();
    const dlg = dialog(page, "Supersede " + KEY.stranded + "?");
    await dlg.getByRole("button", { name: "Supersede", exact: true }).click();
    const alert = dlg.getByRole("alert");
    await expect(alert).toContainText("backup set production/auth-config's key provider");
    await expect(alert).toContainText("still yields key " + KEY.stranded);
    await expect(alert).toContainText("point it at the new key first");
    await expect(alert).toContainText("retnd encryption backup-set production/auth-config --mode required --external-file NEW --keep-previous");
    await expect(dlg).toBeVisible();
    await dlg.getByRole("button", { name: "Not now" }).click();
    await expect(keyRow(c, KEY.stranded).locator("[data-key-state]")).toHaveText("Active");
  });
});

test.describe("#1516 keep-checkbox-on-the-external-dialog", () => {
  const open = async (c: Locator, page: Page) => {
    await c.getByRole("button", { name: "Use an external key reference instead" }).click();
    return dialog(page, "Use an external key reference");
  };

  test("is ticked by default when the current provider is external and its key has copies, and the echo carries --keep-previous", async ({ page }) => {
    const c = await card(page, SCENARIO.rotation);
    const dlg = await open(c, page);
    const keep = dlg.getByRole("checkbox", { name: "Keep the current reference for reading copies already written" });
    await expect(keep).toBeChecked();
    await dlg.getByRole("textbox", { name: "Path to the key file" }).fill("/etc/retnd/keys/age-2027.txt");
    await expect(dlg.getByText("retnd encryption policy patch --external-file /etc/retnd/keys/age-2027.txt --keep-previous", { exact: true })).toBeVisible();
    await keep.uncheck();
    await expect(dlg.getByText("retnd encryption policy patch --external-file /etc/retnd/keys/age-2027.txt", { exact: true })).toBeVisible();
    await expect(dlg.getByText("--keep-previous")).toHaveCount(0);
  });

  test("says where the old reference goes and what stays readable", async ({ page }) => {
    const c = await card(page, SCENARIO.rotation);
    const dlg = await open(c, page);
    await expect(dlg).toContainText("moves into Kept for reading");
    await expect(dlg).toContainText("stay readable until you re-encrypt them and retire their key");
  });

  test("is not drawn when the current provider is managed", async ({ page }) => {
    const c = await card(page, "encryption-confirmed");
    const dlg = await open(c, page);
    await expect(dlg.getByRole("checkbox", { name: /Keep the current reference/ })).toHaveCount(0);
  });

  test("saving with it ticked opens Supersede at once for the key left behind, and Not now leaves the row's prompt", async ({ page }) => {
    const c = await card(page, SCENARIO.replace);
    await expect(keyRow(c, KEY.stranded).getByRole("button", { name: "Supersede" })).toHaveCount(0);
    const dlg = await open(c, page);
    await dlg.getByRole("textbox", { name: "Path to the key file" }).fill("/etc/retnd/keys/age-2026.txt");
    await dlg.getByRole("button", { name: "Save reference" }).click();
    const sup = dialog(page, "Supersede " + KEY.stranded + "?");
    await expect(sup).toBeVisible();
    await expect(kept(c)).toHaveCount(1);
    await expect(kept(c).nth(0)).toContainText("file /etc/retnd/keys/age-2025.txt");
    await sup.getByRole("button", { name: "Not now" }).click();
    await expect(keyRow(c, KEY.stranded).getByRole("button", { name: "Supersede" })).toBeVisible();
    await expect(keyRow(c, KEY.stranded).locator("[data-supersede-prompt]")).toBeVisible();
  });

  test("saving with it unticked opens no Supersede prompt and keeps nothing for reading", async ({ page }) => {
    const c = await card(page, SCENARIO.replace);
    const dlg = await open(c, page);
    await dlg.getByRole("checkbox", { name: "Keep the current reference for reading copies already written" }).uncheck();
    await dlg.getByRole("textbox", { name: "Path to the key file" }).fill("/etc/retnd/keys/age-2026.txt");
    await dlg.getByRole("button", { name: "Save reference" }).click();
    await expect(dlg).toBeHidden();
    await expect(c.locator("[data-kept-references]")).toHaveCount(0);
  });
});

test.describe("#1516 tooltips", () => {
  test("Supersede, Forget and the keep checkbox each explain what they do from the code", async ({ page }) => {
    const c = await card(page, SCENARIO.forgettable);
    await keyRow(c, KEY.stranded).getByRole("button", { name: "Supersede" }).hover();
    await expect(page.locator(".tooltip__pop:visible")).toContainText("Refused while any key provider");
    await kept(c).nth(1).getByRole("button", { name: "Forget" }).hover();
    await expect(page.locator(".tooltip__pop:visible")).toContainText("Refused while it still opens");
  });
});
